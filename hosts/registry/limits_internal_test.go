package registry

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content/oci"
)

// TestNamesMatchTheSharedCases runs the repository of each case of
// markup/testdata/gooey-sources.json, which markup and the Rust client
// check, through checkName: a good Source's repository passes, and one
// that markup refuses for its repository (the pattern or the length) is
// 400 NAME_INVALID. The other reasons are about the host, the port or
// the rest of the URL, which the server never sees as a name.
func TestNamesMatchTheSharedCases(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "markup", "testdata", "gooey-sources.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Source, Reason string }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	good, bad := 0, 0
	for _, c := range cases {
		rest, ok := strings.CutPrefix(c.Source, "gooey://")
		if !ok {
			continue
		}
		_, name, _ := strings.Cut(rest, "/")
		err := checkName(name)
		switch {
		case c.Reason == "":
			good++
			if err != nil {
				t.Errorf("%s: checkName(%q) = %v; want nil", c.Source, name, err)
			}
		case strings.HasPrefix(c.Reason, "repository "):
			bad++
			var ae *apiError
			if !errors.As(err, &ae) || ae.status != http.StatusBadRequest || ae.code != "NAME_INVALID" {
				t.Errorf("%s: checkName(%q) = %v; want 400 NAME_INVALID", c.Source, name, err)
			}
		}
	}
	if good == 0 || bad == 0 {
		t.Fatalf("%d good and %d bad repository cases; want some of each", good, bad)
	}
}

// packOf writes a one-layer pack holding data, tagged v1, at dir, and
// returns the layer's descriptor.
func packOf(t *testing.T, dir string, data []byte) ocispec.Descriptor {
	t.Helper()
	ctx := context.Background()
	store, err := oci.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := oras.PushBytes(ctx, store, "application/vnd.gooey.pack.v1+wasm", data)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := oras.PackManifest(ctx, store, oras.PackManifestVersion1_1, "application/vnd.gooey.pack.v1",
		oras.PackManifestOptions{Layers: []ocispec.Descriptor{layer}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Tag(ctx, manifest, "v1"); err != nil {
		t.Fatal(err)
	}
	return layer
}

// withWriteTime sets writeFloor and writeRate for one test.
func withWriteTime(t *testing.T, floor time.Duration, rate int64) {
	oldFloor, oldRate := writeFloor, writeRate
	writeFloor, writeRate = floor, rate
	t.Cleanup(func() { writeFloor, writeRate = oldFloor, oldRate })
}

// blobServer serves a 32 MiB blob from a real http.Server with no
// WriteTimeout and the ReadTimeout readTimeout (0: none), and returns
// the server, the blob's path, its size, and a channel that receives
// once the handler has returned.
func blobServer(t *testing.T, readTimeout time.Duration) (*httptest.Server, string, int64, <-chan struct{}) {
	t.Helper()
	root := t.TempDir()
	data := make([]byte, 32<<20)
	for i := range data {
		data[i] = byte(i)
	}
	layer := packOf(t, filepath.Join(root, "acme", "big"), data)
	h := Handler(root)
	done := make(chan struct{}, 16)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		done <- struct{}{}
	}))
	srv.Config.ReadTimeout = readTimeout
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, "/v2/acme/big/blobs/" + layer.Digest.String(), layer.Size, done
}

// get sends a GET of path on a new connection to srv and returns the
// connection, its reader at the start of the body, and the status code.
func get(t *testing.T, srv *httptest.Server, path string) (net.Conn, *bufio.Reader, int) {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n", path)
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn, r, resp.StatusCode
}

// A client that stops reading a blob is cut off at the deadline, which
// frees the handler and the blob's file.
func TestAStalledBlobReadIsCutOff(t *testing.T) {
	withWriteTime(t, 300*time.Millisecond, 1<<30)
	srv, path, _, done := blobServer(t, 0)
	_, _, code := get(t, srv, path)
	if code != http.StatusOK {
		t.Fatalf("status %d; want 200", code)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler still writes 10 s after the client stopped reading")
	}
}

// A client that reads a blob slower than writeFloor allows, but faster
// than writeRate, gets all of it: the deadline grows with the size.
func TestASlowBlobReadWithinTheRateCompletes(t *testing.T) {
	withWriteTime(t, 200*time.Millisecond, 8<<20)
	srv, path, size, _ := blobServer(t, 0)
	took := slowRead(t, srv, path, size)
	if took < writeFloor {
		t.Fatalf("the read took %v, under writeFloor %v: it does not show the deadline grows", took, writeFloor)
	}
}

// A server's ReadTimeout, which gooey-registry sets, does not cut a blob
// that a client reads for longer than it: the handler reads no body, and
// the response's own write deadline is what bounds the write.
func TestAReadTimeoutDoesNotCutASlowBlobRead(t *testing.T) {
	withWriteTime(t, 200*time.Millisecond, 8<<20)
	readTimeout := 300 * time.Millisecond
	srv, path, size, _ := blobServer(t, readTimeout)
	if took := slowRead(t, srv, path, size); took < readTimeout {
		t.Fatalf("the read took %v, under the ReadTimeout %v: it shows nothing", took, readTimeout)
	}
}

// slowRead GETs path from srv and reads the body 256 KiB at a time with
// a 12 ms pause, about 20 MiB/s; it fails unless all size bytes arrive,
// and returns how long the body took.
func slowRead(t *testing.T, srv *httptest.Server, path string, size int64) time.Duration {
	t.Helper()
	_, r, code := get(t, srv, path)
	if code != http.StatusOK {
		t.Fatalf("status %d; want 200", code)
	}
	began := time.Now()
	buf := make([]byte, 256<<10)
	var got int64
	for {
		n, err := io.ReadFull(r, buf)
		got += int64(n)
		if err != nil {
			break
		}
		time.Sleep(12 * time.Millisecond)
	}
	took := time.Since(began)
	if got != size {
		t.Fatalf("read %d of %d bytes in %v", got, size, took)
	}
	return took
}

func TestWriteTimeGrowsWithTheSize(t *testing.T) {
	for _, c := range []struct {
		size int64
		want time.Duration
	}{
		{0, time.Minute},
		{64 << 10, time.Minute + time.Second},
		{64 << 20, time.Minute + 1024*time.Second},
		{1 << 62, maxWriteTime},
	} {
		if got := writeTime(c.size); got != c.want {
			t.Errorf("writeTime(%d) = %v; want %v", c.size, got, c.want)
		}
	}
}
