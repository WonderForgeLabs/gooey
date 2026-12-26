package mcp

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

// idleHost is an app nobody drives. These tests are about the listener,
// and running apps would share the property graph, which one process has
// one of.
type idleHost struct{}

func (idleHost) Post(func())               {}
func (idleHost) Composer() *gooey.Composer { return nil }
func (idleHost) Swap(gooey.Component)      {}

func serveOn(t *testing.T, addr, portFile string) *Server {
	t.Helper()
	s, err := Serve(idleHost{}, Options{Addr: addr, PortFile: portFile})
	if err != nil {
		t.Fatalf("Serve(%q): %v", addr, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestRestartKeepsThePort is issue #344: a client is registered against
// a URL, and that URL has to be good after the app restarts.
func TestRestartKeepsThePort(t *testing.T) {
	// The directory does not exist yet, as on a first run.
	file := filepath.Join(t.TempDir(), "gooey", "mcp", "app.port")

	first := serveOn(t, "", file)
	url := first.URL()
	first.Close()

	for range 3 {
		again := serveOn(t, "127.0.0.1:0", file)
		if again.URL() != url {
			t.Fatalf("URL after a restart = %s, want %s", again.URL(), url)
		}
		again.Close()
	}

	if runtime.GOOS == "windows" {
		return // no permission bits
	}
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("port file mode = %o, want 600", perm)
	}
}

// TestCloseFreesThePort: http.Server.Close closes only a listener its
// accept loop has reached, so a Close right after Serve has to free the
// port itself, or the next start finds it taken.
func TestCloseFreesThePort(t *testing.T) {
	for range 200 {
		s := serveOn(t, "", "")
		addr := s.Addr()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("the port is still taken after Close: %v", err)
		}
		ln.Close()
	}
}

// TestSecondInstanceDoesNotTakeTheRememberedPort: two instances at once
// both serve (#188), and the second does not cost the first its URL.
func TestSecondInstanceDoesNotTakeTheRememberedPort(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.port")

	first := serveOn(t, "", file)
	second := serveOn(t, "", file)
	if first.Addr() == second.Addr() {
		t.Fatalf("both instances report %s", first.Addr())
	}
	for _, s := range []*Server{first, second} {
		c, err := net.Dial("tcp", s.Addr())
		if err != nil {
			t.Fatalf("an instance does not answer: %v", err)
		}
		c.Close()
	}
	url := first.URL()

	// The first restarts while the second still runs.
	first.Close()
	first = serveOn(t, "", file)
	if first.URL() != url {
		t.Fatalf("first instance came back on %s, want %s", first.URL(), url)
	}

	// Both restart.
	first.Close()
	second.Close()
	first = serveOn(t, "", file)
	second = serveOn(t, "", file)
	if first.URL() != url {
		t.Errorf("first instance came back on %s, want %s", first.URL(), url)
	}
	if second.Addr() == first.Addr() {
		t.Errorf("both instances report %s", first.Addr())
	}
}

// TestInstancesThatStartTogetherRememberOnePort: with nothing remembered
// yet, every one of them has a port to write and one write must win.
func TestInstancesThatStartTogetherRememberOnePort(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.port")
	if err := writePort(file, 40001); err != nil {
		t.Fatal(err)
	}
	// The late half of the race: it saw no file, and there is one now.
	if err := writePort(file, 40002); err != nil {
		t.Fatal(err)
	}
	if p, ok := readPort(file); !ok || p != 40001 {
		t.Fatalf("remembered %d, %v; want the first port written, 40001", p, ok)
	}

	file = filepath.Join(dir, "together.port")
	lns := make([]net.Listener, 8)
	var wg sync.WaitGroup
	for i := range lns {
		wg.Go(func() {
			ln, err := Listen("127.0.0.1:0", file)
			if err != nil {
				t.Error(err)
				return
			}
			lns[i] = ln
		})
	}
	wg.Wait()
	p, ok := readPort(file)
	if !ok {
		t.Fatal("nothing remembered")
	}
	owned := false
	for _, ln := range lns {
		if ln == nil {
			continue
		}
		owned = owned || portOf(t, ln.Addr().String()) == p
		ln.Close()
	}
	if !owned {
		t.Errorf("remembered port %d belongs to none of the instances", p)
	}
	left, err := filepath.Glob(filepath.Join(dir, "*.tmp*"))
	if err != nil || len(left) != 0 {
		t.Errorf("temporary files left behind: %v (%v)", left, err)
	}
}

// TestTakenPortFallsBack: another program has the port, so this run gets
// a different one and the remembered one is tried again next time.
func TestTakenPortFallsBack(t *testing.T) {
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	taken := portOf(t, other.Addr().String())
	file := filepath.Join(t.TempDir(), "app.port")
	writeFile(t, file, strconv.Itoa(taken))

	s := serveOn(t, "", file)
	if portOf(t, s.Addr()) == taken {
		t.Fatalf("server reports the port another program holds, %d", taken)
	}
	s.Close()
	other.Close()
	if s = serveOn(t, "", file); portOf(t, s.Addr()) != taken {
		t.Errorf("port = %d once %d is free again, want the remembered one", portOf(t, s.Addr()), taken)
	}
}

// TestBadPortFileIsNothingRemembered: whatever the file holds, the server
// starts, and the port it got replaces the content.
func TestBadPortFileIsNothingRemembered(t *testing.T) {
	for name, content := range map[string]string{
		"empty":        "",
		"words":        "not a port",
		"zero":         "0",
		"negative":     "-45975",
		"privileged":   "80",
		"out of range": "65536",
		"overflow":     strings.Repeat("9", 40),
		"an address":   "0.0.0.0:45975",
		"two numbers":  "45975 45976",
		"binary":       "\x00\xff\x00",
		"huge":         strings.Repeat(" ", 1<<20) + "45975",
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "app.port")
			writeFile(t, file, content)
			s := serveOn(t, "", file)
			want := s.Addr()
			if p, ok := readPort(file); !ok || p != portOf(t, want) {
				t.Fatalf("remembered %d, %v; want the port in use, %s", p, ok, want)
			}
			s.Close()
			if s = serveOn(t, "", file); s.Addr() != want {
				t.Errorf("address after a restart = %s, want %s", s.Addr(), want)
			}
		})
	}
}

// TestUnusablePortFileIsNotFatal: no place to write is no reason to
// refuse to serve.
func TestUnusablePortFileIsNotFatal(t *testing.T) {
	dir := t.TempDir()
	notADir := filepath.Join(dir, "file")
	writeFile(t, notADir, "x")
	for name, file := range map[string]string{
		"a directory":         dir,
		"parent is no folder": filepath.Join(notADir, "app.port"),
	} {
		t.Run(name, func(t *testing.T) {
			if s := serveOn(t, "", file); s.Addr() == "" {
				t.Error("not listening")
			}
		})
	}
	if got := fileText(t, notADir); got != "x" {
		t.Errorf("an unrelated file now holds %q", got)
	}
}

// TestExplicitPortWins: a port the caller names is bound as given. The
// file is neither read nor written, or one -mcp 127.0.0.1:7778 would move
// every later default run onto 7778.
func TestExplicitPortWins(t *testing.T) {
	// Free, and free again once closed.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	probe.Close()

	file := filepath.Join(t.TempDir(), "app.port")
	s := serveOn(t, addr, file)
	if s.Addr() != addr {
		t.Errorf("Addr = %s, want %s", s.Addr(), addr)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("an explicit port was remembered: %v", err)
	}
	s.Close()

	remembered := "40001\n"
	writeFile(t, file, remembered)
	if s = serveOn(t, addr, file); s.Addr() != addr {
		t.Errorf("Addr = %s with a port remembered, want %s", s.Addr(), addr)
	}
	if got := fileText(t, file); got != remembered {
		t.Errorf("port file = %q, want it left at %q", got, remembered)
	}
	// Taken is an error here, not a reason to pick another.
	if ln, err := Listen(addr, file); err == nil {
		ln.Close()
		t.Errorf("Listen(%s) gave %s while the port was taken", addr, ln.Addr())
	}
}

// TestRememberedPortKeepsTheHost: the file supplies a port and never a
// host, for the first bind and for the fallback.
func TestRememberedPortKeepsTheHost(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.port")
	for _, step := range []string{"first run", "remembered", "fallback"} {
		s := serveOn(t, "localhost:0", file)
		host, _, err := net.SplitHostPort(s.Addr())
		if err != nil {
			t.Fatal(err)
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			t.Errorf("%s: bound %s for localhost:0", step, s.Addr())
		}
		if step == "first run" {
			s.Close()
		}
	}
}

// TestNoPortFileRemembersNothing: the default writes to nobody's disk.
func TestNoPortFileRemembersNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	serveOn(t, "", "")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("config directory holds %v (%v), want nothing", entries, err)
	}
}

func TestUserPortFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	a, b := UserPortFile("gooey-a"), UserPortFile("gooey-b")
	if a == b {
		t.Errorf("two apps share %s", a)
	}
	for _, p := range []string{a, b} {
		if !strings.HasPrefix(p, dir) {
			t.Errorf("%s is outside the user's config directory %s", p, dir)
		}
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("AppData", "")
	if got := UserPortFile("gooey-a"); got != "" {
		t.Errorf("with no config directory got %q, want nothing", got)
	}
}
