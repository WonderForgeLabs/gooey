package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestServeListensAndPrintsItsAddress(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, "127.0.0.1:0", root, pw)
		pw.Close()
	}()

	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatalf("reading serve's line: %v (got %q)", err, line)
	}
	go io.Copy(io.Discard, pr)
	m := regexp.MustCompile(`^gooey-registry: serving (.+) on http://(127\.0\.0\.1:[1-9][0-9]*)/v2/\n$`).FindStringSubmatch(line)
	if m == nil || m[1] != root {
		t.Fatalf("serve wrote %q, want gooey-registry: serving %s on http://127.0.0.1:<port>/v2/", line, root)
	}

	resp, err := http.Get("http://" + m[2] + "/v2/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "{}" {
		t.Errorf("GET /v2/: %d %q, want 200 {}", resp.StatusCode, body)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v after the cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return within 5 s of the cancel")
	}
}

func TestTheServerTimesOutIdleConnectionsButNotWrites(t *testing.T) {
	srv := newServer(t.TempDir())
	if srv.ReadHeaderTimeout != 10*time.Second || srv.ReadTimeout != 30*time.Second ||
		srv.IdleTimeout != 60*time.Second || srv.WriteTimeout != 0 {
		t.Errorf("ReadHeaderTimeout %v, ReadTimeout %v, IdleTimeout %v, WriteTimeout %v; "+
			"want 10s, 30s, 60s and none (a blob may be large)",
			srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout, srv.WriteTimeout)
	}
}

// TestARootThatIsNotADirectoryExits2 runs main in a child process.
func TestARootThatIsNotADirectoryExits2(t *testing.T) {
	if root := os.Getenv("GOOEY_REGISTRY_TEST_ROOT"); root != "" {
		os.Args = []string{"gooey-registry", "-addr", "127.0.0.1:0", root}
		main()
		return
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{filepath.Join(dir, "missing"), file} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestARootThatIsNotADirectoryExits2$")
		cmd.Env = append(os.Environ(), "GOOEY_REGISTRY_TEST_ROOT="+root)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Errorf("ROOT %s: %v, want exit status 2 (stderr %q)", root, err, stderr.String())
		}
		if !strings.Contains(stderr.String(), "gooey-registry: ROOT "+root) || strings.Contains(stderr.String(), "serving") {
			t.Errorf("ROOT %s: stderr %q, want a line naming the root and no serving line", root, stderr.String())
		}
	}
}
