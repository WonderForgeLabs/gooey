package registry

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content/oci"
)

// layoutAt writes a one-layer pack tagged v1 at dir, as
// `oras push --oci-layout` does.
func layoutAt(t *testing.T, dir string) {
	t.Helper()
	ctx := context.Background()
	store, err := oci.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := oras.PushBytes(ctx, store, "application/vnd.gooey.pack.v1+wasm", []byte("wasm"))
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
}

func status(h *handler, path string) int {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code
}

func (h *handler) entries() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.good)
}

func TestADeletedLayoutLeavesTheCache(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "acme", "str")
	layoutAt(t, dir)
	h := Handler(root).(*handler)
	if got := status(h, "/v2/acme/str/manifests/v1"); got != http.StatusOK {
		t.Fatalf("first request: %d", got)
	}
	if h.entries() != 1 {
		t.Fatalf("%d cache entries after the first request, want 1", h.entries())
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if got := status(h, "/v2/acme/str/manifests/v1"); got != http.StatusNotFound {
		t.Errorf("after the layout went: %d, want 404", got)
	}
	if h.entries() != 0 {
		t.Errorf("%d cache entries after the layout went, want 0", h.entries())
	}
}

// A layout removed and made again can get the old directory's inode
// back. Its entry is planted under the new directory's key to stand for
// that; the directory's own stamp must still tell them apart.
func TestARecreatedLayoutNeverServesTheOldIndex(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "acme", "str")
	layoutAt(t, dir)
	h := Handler(root).(*handler)
	if got := status(h, "/v2/acme/str/manifests/v1"); got != http.StatusOK {
		t.Fatalf("first request: %d", got)
	}
	h.mu.Lock()
	var old goodIndex
	for _, e := range h.good {
		old = e
	}
	h.mu.Unlock()

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	layoutAt(t, dir)
	if err := os.WriteFile(filepath.Join(dir, ocispec.ImageIndexFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	top, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := dirIdentity(top, dir)
	top.Close()
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.good = map[string]goodIndex{key: old}
	h.mu.Unlock()

	if got := status(h, "/v2/acme/str/manifests/v1"); got != http.StatusNotFound {
		t.Errorf("a recreated layout with a torn index.json: %d, want 404, not the old layout's manifest", got)
	}
}

// warm makes one good request, so the cache holds the layout's entry.
func warm(t *testing.T) (h *handler, dir string) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "acme", "str")
	layoutAt(t, dir)
	h = Handler(root).(*handler)
	if got := status(h, "/v2/acme/str/manifests/v1"); got != http.StatusOK {
		t.Fatalf("first request: %d", got)
	}
	if h.entries() != 1 {
		t.Fatalf("%d cache entries after the first request, want 1", h.entries())
	}
	return h, dir
}

// wantEntryServes breaks index.json and checks that the entry is still
// there to serve in its place.
func wantEntryServes(t *testing.T, h *handler, dir, what string) {
	t.Helper()
	if h.entries() != 1 {
		t.Errorf("%s: %d cache entries, want 1", what, h.entries())
	}
	if err := os.WriteFile(filepath.Join(dir, ocispec.ImageIndexFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := status(h, "/v2/acme/str/manifests/v1"); got != http.StatusOK {
		t.Errorf("%s, then a torn index.json: %d, want 200 from the last good copy", what, got)
	}
}

func TestACancelledRequestKeepsTheEntry(t *testing.T) {
	h, dir := warm(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v2/acme/str/manifests/v1", nil).WithContext(ctx))
	wantEntryServes(t, h, dir, "a cancelled request")
}

func TestATransientErrorKeepsTheEntry(t *testing.T) {
	for _, c := range []struct {
		what   string
		inject func() (restore func())
	}{
		{"EMFILE opening a directory of the walk", func() func() {
			saved := openSub
			openSub = func(*os.Root, string) (*os.Root, error) {
				return nil, &fs.PathError{Op: "openat", Path: "acme", Err: syscall.EMFILE}
			}
			return func() { openSub = saved }
		}},
		{"EIO on the oci-layout check", func() func() {
			saved := statIn
			statIn = func(r *os.Root, name string) (fs.FileInfo, error) {
				if name == ocispec.ImageLayoutFile {
					return nil, &fs.PathError{Op: "statat", Path: name, Err: syscall.EIO}
				}
				return saved(r, name)
			}
			return func() { statIn = saved }
		}},
		{"EIO reading index.json", func() func() {
			saved := readIndex
			readIndex = func(*os.Root) ([]byte, error) {
				return nil, &fs.PathError{Op: "read", Path: ocispec.ImageIndexFile, Err: syscall.EIO}
			}
			return func() { readIndex = saved }
		}},
	} {
		t.Run(c.what, func(t *testing.T) {
			h, dir := warm(t)
			// A new stamp, so the request reads index.json again.
			if err := os.Chtimes(filepath.Join(dir, ocispec.ImageIndexFile), time.Now(), time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			restore := c.inject()
			status(h, "/v2/acme/str/manifests/v1")
			restore()
			wantEntryServes(t, h, dir, c.what)
		})
	}
}

func TestAGoneLayoutLeavesTheCache(t *testing.T) {
	for _, c := range []struct {
		what   string
		remove func(dir string) error
	}{
		{"its oci-layout removed", func(dir string) error { return os.Remove(filepath.Join(dir, ocispec.ImageLayoutFile)) }},
		{"its index.json removed", func(dir string) error { return os.Remove(filepath.Join(dir, ocispec.ImageIndexFile)) }},
		{"its directory replaced by a file", func(dir string) error {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			return os.WriteFile(dir, nil, 0o644)
		}},
	} {
		t.Run(c.what, func(t *testing.T) {
			h, dir := warm(t)
			if err := c.remove(dir); err != nil {
				t.Fatal(err)
			}
			if got := status(h, "/v2/acme/str/manifests/v1"); got != http.StatusNotFound {
				t.Errorf("%d, want 404", got)
			}
			if h.entries() != 0 {
				t.Errorf("%d cache entries, want 0", h.entries())
			}
		})
	}
}
