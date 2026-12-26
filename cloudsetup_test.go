package gooey

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// .claude/cloud-setup.sh installs what the Verify section of CLAUDE.md
// needs in a Claude Code cloud session. It runs in every session of
// everybody who works on this repo, so these tests hold what a review
// cannot see: it stays off other machines, it finds its pins in ci.yml,
// and a failed download neither stops the session nor passes for a success.
const cloudSetup = ".claude/cloud-setup.sh"

func TestCloudSetupRunsWhenASessionStarts(t *testing.T) {
	var settings struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readFileString(t, ".claude/settings.json")), &settings); err != nil {
		t.Fatal(err)
	}
	var on []string
	for _, group := range settings.Hooks["SessionStart"] {
		for _, h := range group.Hooks {
			if h.Type == "command" && h.Command == `"$CLAUDE_PROJECT_DIR"/`+cloudSetup {
				on = append(on, strings.Split(group.Matcher, "|")...)
			}
		}
	}
	if got := strings.Join(on, " "); got != "startup resume" {
		t.Errorf("settings.json runs %s on %q, want \"startup resume\"", cloudSetup, got)
	}
	info, err := os.Stat(cloudSetup)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
		t.Errorf("%s is not executable, so the hook cannot run it", cloudSetup)
	}
}

func TestCloudSetupFindsItsPinsInCI(t *testing.T) {
	needsLinuxAMD64(t)
	out, err := exec.Command(cloudSetup, "--pins").Output()
	if err != nil {
		t.Fatalf("%s no longer gives one checksum and one URL per tool: %v\n%s", ciWorkflow, err, out)
	}
	pin := regexp.MustCompile(`^(\S+) [0-9a-f]{64} https://github\.com/[\w.-]+/[\w.-]+/releases/download/v[0-9][\w./-]+$`)
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		m := pin.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("not a name, a sha256 and a release URL: %q", line)
			continue
		}
		names = append(names, m[1])
	}
	if got := strings.Join(names, " "); got != "componentize-go opa oras" {
		t.Errorf("pins for %q, want componentize-go, opa and oras", got)
	}
}

func TestCloudSetupTouchesNothingOutsideACloudSession(t *testing.T) {
	for _, remote := range []string{"", "false"} {
		s := newCloudSession(t)
		s.remote = remote
		if out := s.run(t); out != "" {
			t.Errorf("CLAUDE_CODE_REMOTE=%q: printed %q", remote, out)
		}
		if calls := s.calls(t); calls != "" {
			t.Errorf("CLAUDE_CODE_REMOTE=%q: ran\n%s", remote, calls)
		}
		left, err := os.ReadDir(s.home)
		if err != nil {
			t.Fatal(err)
		}
		if len(left) != 0 {
			t.Errorf("CLAUDE_CODE_REMOTE=%q: wrote %v in the home directory", remote, left)
		}
	}
}

// The Node that ci.yml names is used where the machine has it, and missed
// where it has another.
func TestCloudSetupWantsTheNodeThatCINames(t *testing.T) {
	s := newCloudSession(t)
	if err := os.Rename(filepath.Join(s.opt, "node24"), filepath.Join(s.opt, "node22")); err != nil {
		t.Fatal(err)
	}
	if out := s.run(t); !strings.Contains(out, "NOT complete. Failed: node.") {
		t.Errorf("with Node 22 alone, it said:\n%s", out)
	}
}

// One session through its whole life: no answer, no network, then a download that is
// not the pinned file, then the real ones, then a resume.
func TestCloudSetupSaysWhatFailedAndPicksUpWhereItStopped(t *testing.T) {
	s := newCloudSession(t)
	tools := []string{"componentize-go", "opa", "oras"}

	// A server that never answers: the run ends itself, before the hook's own
	// time limit would end it and lose what it has to say.
	for _, name := range tools {
		if err := os.Rename(filepath.Join(s.serve, name), filepath.Join(s.serve, name+".late")); err != nil {
			t.Fatal(err)
		}
	}
	rustLate := filepath.Join(s.serve, "rust.late")
	writeBytes(t, rustLate, nil, 0o644)
	s.limit = "1"
	began := time.Now()
	out := s.run(t)
	if !strings.Contains(out, "NOT complete. Failed: componentize-go opa oras rust rust-crates.") {
		t.Errorf("with downloads that hang, it said:\n%s", out)
	}
	if took := time.Since(began); took > 40*time.Second {
		t.Errorf("a download that hangs went on for %v after the limit", took)
	}
	s.limit = ""
	if err := os.Remove(rustLate); err != nil {
		t.Fatal(err)
	}
	for _, name := range tools {
		if err := os.Rename(filepath.Join(s.serve, name+".late"), filepath.Join(s.serve, name)); err != nil {
			t.Fatal(err)
		}
	}

	good := map[string][]byte{}
	for _, name := range tools {
		path := filepath.Join(s.serve, name)
		good[name] = readBytes(t, path)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	out = s.run(t)
	if !strings.Contains(out, "NOT complete. Failed: componentize-go opa oras.") {
		t.Errorf("with no download working, it said:\n%s", out)
	}

	for _, name := range tools {
		writeBytes(t, filepath.Join(s.serve, name), []byte("not the pinned file"), 0o644)
	}
	out = s.run(t)
	if !strings.Contains(out, "NOT complete. Failed: componentize-go opa oras.") {
		t.Errorf("with downloads that do not match their checksums, it said:\n%s", out)
	}
	for _, name := range tools {
		if _, err := os.Stat(filepath.Join(s.home, ".local/bin", name)); err == nil {
			t.Errorf("%s was installed although its checksum is wrong", name)
		}
	}

	for _, name := range tools {
		writeBytes(t, filepath.Join(s.serve, name), good[name], 0o644)
	}
	if out = s.run(t); !strings.Contains(out, "cloud setup: ready") {
		t.Fatalf("with every download working, it said:\n%s", out)
	}
	for _, name := range tools {
		got, err := exec.Command(filepath.Join(s.home, ".local/bin", name)).Output()
		if err != nil || strings.TrimSpace(string(got)) != name {
			t.Errorf("the installed %s printed %q, %v", name, got, err)
		}
	}
	env := string(readBytes(t, s.envFile))
	if want := s.opt + "/node24/bin:"; !strings.Contains(env, want) {
		t.Errorf("the environment file does not put %s on PATH:\n%s", want, env)
	}

	if err := os.Remove(s.callsFile); err != nil {
		t.Fatal(err)
	}
	if out = s.run(t); !strings.Contains(out, "cloud setup: ready") {
		t.Errorf("the second run said:\n%s", out)
	}
	if calls := s.calls(t); strings.Contains(calls, "curl") {
		t.Errorf("the second run downloaded again:\n%s", calls)
	}
	if again := string(readBytes(t, s.envFile)); again != env {
		t.Errorf("the second run changed the environment file from\n%s\nto\n%s", env, again)
	}
}

// cloudSession is a copy of the script in a repo of its own, with a ci.yml
// that pins tools this test made, and stand-ins for every command that
// would reach the network or this checkout.
type cloudSession struct {
	remote, repo, home, bin, serve, opt, limit, callsFile, envFile string
}

func newCloudSession(t *testing.T) *cloudSession {
	t.Helper()
	needsLinuxAMD64(t)
	dir := t.TempDir()
	s := &cloudSession{
		remote:    "true",
		repo:      filepath.Join(dir, "repo"),
		home:      filepath.Join(dir, "home"),
		bin:       filepath.Join(dir, "bin"),
		serve:     filepath.Join(dir, "serve"),
		opt:       filepath.Join(dir, "opt"),
		callsFile: filepath.Join(dir, "calls"),
		envFile:   filepath.Join(dir, "env"),
	}
	for _, d := range []string{s.home, s.bin, s.serve, filepath.Join(s.opt, "node24/bin"), filepath.Join(s.repo, ".claude"), filepath.Join(s.repo, ".github/workflows"), filepath.Join(s.repo, "hosts/rust")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeBytes(t, filepath.Join(s.repo, cloudSetup), readBytes(t, cloudSetup), 0o755)

	tool := func(name string, archive bool) string {
		b := []byte("#!/bin/sh\necho " + name + "\n")
		if archive {
			b = tarGz(t, name, b)
		}
		writeBytes(t, filepath.Join(s.serve, name), b, 0o644)
		return fmt.Sprintf("%x", sha256.Sum256(b))
	}
	ci := fmt.Sprintf(`
          COMPONENTIZE_GO_SHA256: %s
            https://github.com/bytecodealliance/componentize-go/releases/download/v1.2.3/componentize-go-linux-amd64.tar.gz
          OPA_VERSION: 1.2.3
          OPA_SHA256: %s
            "https://github.com/open-policy-agent/opa/releases/download/v${OPA_VERSION}/opa_linux_amd64_static"
          ORAS_SHA256: %s
            https://github.com/oras-project/oras/releases/download/v1.2.3/oras_1.2.3_linux_amd64.tar.gz
          node-version: 24
`, tool("componentize-go", true), tool("opa", false), tool("oras", true))
	writeBytes(t, filepath.Join(s.repo, ciWorkflow), []byte(ci), 0o644)

	log := "#!/bin/sh\necho \"${0##*/} $*\" >> '" + s.callsFile + "'\n"
	writeBytes(t, filepath.Join(s.bin, "go"), []byte(log), 0o755)
	// While the toolchain is late, cargo is only rustup's: it downloads the
	// toolchain, unless the caller tells it not to.
	late := "[ -e '" + filepath.Join(s.serve, "rust.late") + "' ] || exit 0\n"
	writeBytes(t, filepath.Join(s.bin, "rustup"), []byte(log+late+"exec sleep 60\n"), 0o755)
	writeBytes(t, filepath.Join(s.bin, "cargo"), []byte(log+late+`[ "${RUSTUP_AUTO_INSTALL:-}" != 0 ] || exit 1
exec sleep 60
`), 0o755)
	writeBytes(t, filepath.Join(s.opt, "node24/bin/node"), []byte("#!/bin/sh\necho v24.0.0\n"), 0o755)
	writeBytes(t, filepath.Join(s.bin, "node"), []byte("#!/bin/sh\necho v22.0.0\n"), 0o755)
	writeBytes(t, filepath.Join(s.bin, "git"), []byte(log+`case "$*" in *--is-shallow-repository) echo false ;; esac`+"\n"), 0o755)
	writeBytes(t, filepath.Join(s.bin, "curl"), []byte(log+`while [ $# -gt 0 ]; do
  case "$1" in
    -o) out=$2; shift ;;
    */componentize-go/*) name=componentize-go ;;
    */opa/releases/download/v1.2.3/*) name=opa ;;
    */oras/*) name=oras ;;
  esac
  shift
done
[ ! -e '`+s.serve+`'/"$name.late" ] || exec sleep 60
cp '`+s.serve+`'/"$name" "$out"
`), 0o755)
	return s
}

func (s *cloudSession) run(t *testing.T) string {
	t.Helper()
	cmd := exec.Command(filepath.Join(s.repo, cloudSetup))
	cmd.Env = []string{
		"CLAUDE_CODE_REMOTE=" + s.remote,
		"CLAUDE_ENV_FILE=" + s.envFile,
		"GOOEY_CLOUD_SETUP_LIMIT=" + s.limit,
		"GOOEY_CLOUD_SETUP_OPT=" + s.opt,
		"HOME=" + s.home,
		"PATH=" + s.bin + ":/usr/local/bin:/usr/bin:/bin",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s must exit 0 whatever happens: %v\n%s", cloudSetup, err, out)
	}
	return string(out)
}

func (s *cloudSession) calls(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(s.callsFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func needsLinuxAMD64(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skipf("%s is for cloud machines, which are linux/amd64", cloudSetup)
	}
}

func tarGz(t *testing.T, name string, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	// 0644, as componentize-go's release has it.
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readBytes(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeBytes(t *testing.T, name string, b []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(name, b, mode); err != nil {
		t.Fatal(err)
	}
}
