package registry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/memory"
	"oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/registry/remote"

	"github.com/WonderForgeLabs/gooey/hosts/registry"
)

const layerType = "application/vnd.gooey.pack.v1+wasm"

// pack is one layout written the way `oras push --oci-layout` writes it.
type pack struct {
	store         *oci.Store
	dir           string
	manifest      ocispec.Descriptor
	manifestBytes []byte
	layer, config ocispec.Descriptor
	layerBytes    []byte
	configBytes   []byte
}

func pushPack(t *testing.T, root, name string, layer []byte, tags ...string) pack {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(root, filepath.FromSlash(name))
	store, err := oci.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	layerDesc, err := oras.PushBytes(ctx, store, layerType, layer)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := oras.PackManifest(ctx, store, oras.PackManifestVersion1_1, "application/vnd.gooey.pack.v1",
		oras.PackManifestOptions{Layers: []ocispec.Descriptor{layerDesc}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range tags {
		if err := store.Tag(ctx, manifest, tag); err != nil {
			t.Fatal(err)
		}
	}
	mb, err := content.FetchAll(ctx, store, manifest)
	if err != nil {
		t.Fatal(err)
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(mb, &m); err != nil {
		t.Fatal(err)
	}
	cb, err := content.FetchAll(ctx, store, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	return pack{store: store, dir: dir, manifest: manifest, manifestBytes: mb,
		layer: layerDesc, layerBytes: layer, config: m.Config, configBytes: cb}
}

func serve(t *testing.T, root string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(registry.Handler(root))
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, method, url string, header ...string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Header.Get("Docker-Distribution-API-Version"); got != "registry/2.0" {
		t.Errorf("%s %s: Docker-Distribution-API-Version %q, want registry/2.0", method, url, got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("%s %s: Access-Control-Allow-Origin %q, want none", method, url, got)
	}
	return resp, body
}

func wantError(t *testing.T, what string, resp *http.Response, body []byte, status int, code string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Errorf("%s: status %d, want %d (body %s)", what, resp.StatusCode, status, body)
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s: Content-Type %q, want application/json", what, ct)
	}
	var e struct {
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &e); err != nil || len(e.Errors) != 1 {
		t.Errorf("%s: body %s is not one error (%v)", what, body, err)
		return
	}
	if e.Errors[0].Code != code || e.Errors[0].Message == "" {
		t.Errorf("%s: error %+v, want code %s and a message", what, e.Errors[0], code)
	}
}

func TestOrasPullsAPackFromTheHandler(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("the str pack's wasm bytes"), "v1")
	srv := serve(t, root)
	ctx := context.Background()

	repo, err := remote.NewRepository(strings.TrimPrefix(srv.URL, "http://") + "/acme/str")
	if err != nil {
		t.Fatal(err)
	}
	repo.PlainHTTP = true
	dst := memory.New()
	if _, err := oras.Copy(ctx, repo, "v1", dst, "v1", oras.DefaultCopyOptions); err != nil {
		t.Fatalf("oras.Copy: %v", err)
	}
	got, err := content.FetchAll(ctx, dst, p.layer)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, p.layerBytes) {
		t.Errorf("pulled layer %q, want %q", got, p.layerBytes)
	}
}

func TestAPushShowsUpWithoutARestart(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	srv := serve(t, root)
	ctx := context.Background()

	repo, err := remote.NewRepository(strings.TrimPrefix(srv.URL, "http://") + "/acme/str")
	if err != nil {
		t.Fatal(err)
	}
	repo.PlainHTTP = true
	if _, err := repo.Resolve(ctx, "v1"); err != nil {
		t.Fatalf("Resolve v1: %v", err)
	}
	if err := p.store.Tag(ctx, p.manifest, "v2"); err != nil {
		t.Fatal(err)
	}
	desc, err := repo.Resolve(ctx, "v2")
	if err != nil {
		t.Fatalf("Resolve v2 after the push: %v", err)
	}
	if desc.Digest != p.manifest.Digest {
		t.Errorf("v2 resolved to %s, want %s", desc.Digest, p.manifest.Digest)
	}
}

func TestTagsListHonoursNAndLast(t *testing.T) {
	root := t.TempDir()
	pushPack(t, root, "acme/str", []byte("wasm"), "c", "a", "b")
	srv := serve(t, root)

	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", []string{"a", "b", "c"}},
		{"?n=2", []string{"a", "b"}},
		{"?last=a&n=1", []string{"b"}},
		{"?last=c", []string{}},
		{"?n=0", []string{}},
	} {
		resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/tags/list"+c.query)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d (body %s)", c.query, resp.StatusCode, body)
			continue
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: Content-Type %q", c.query, ct)
		}
		var got struct {
			Name string    `json:"name"`
			Tags *[]string `json:"tags"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("%s: %v (body %s)", c.query, err, body)
		}
		if got.Name != "acme/str" || got.Tags == nil || !slices.Equal(*got.Tags, c.want) {
			t.Errorf("%s: body %s, want name acme/str and tags %q", c.query, body, c.want)
		}
	}
	for _, q := range []string{"?n=x", "?n=-1", "?n=", "?n=+2"} {
		resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/tags/list"+q)
		wantError(t, q, resp, body, http.StatusBadRequest, "PAGINATION_NUMBER_INVALID")
	}
}

func TestTheBaseEndpointAnswersEmptyJSON(t *testing.T) {
	srv := serve(t, t.TempDir())
	resp, body := do(t, http.MethodGet, srv.URL+"/v2/")
	if resp.StatusCode != http.StatusOK || string(body) != "{}" {
		t.Errorf("GET /v2/: %d %q, want 200 {}", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("GET /v2/: Content-Type %q", ct)
	}
	resp, body = do(t, http.MethodGet, srv.URL+"/other")
	wantError(t, "GET /other", resp, body, http.StatusNotFound, "NAME_UNKNOWN")
}

func TestEveryOtherMethodIs405(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	srv := serve(t, root)
	routes := []string{
		"/v2/",
		"/v2/acme/str/tags/list",
		"/v2/acme/str/manifests/v1",
		"/v2/acme/str/blobs/" + p.layer.Digest.String(),
	}
	for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodDelete, http.MethodPatch} {
		for _, route := range routes {
			resp, body := do(t, method, srv.URL+route)
			what := method + " " + route
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("%s: status %d, want 405", what, resp.StatusCode)
				continue
			}
			if got := resp.Header.Get("Allow"); got != "GET, HEAD" {
				t.Errorf("%s: Allow %q, want GET, HEAD", what, got)
			}
			wantError(t, what, resp, body, http.StatusMethodNotAllowed, "UNSUPPORTED")
		}
	}
	// Nothing was written into the layout.
	resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/tags/list")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"tags":["v1"]`) {
		t.Errorf("tags after the refused writes: %d %s", resp.StatusCode, body)
	}
}

func TestABadNameIs400AndAMissingOneIs404(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	pushPack(t, root, "str", []byte("other"), "v1")
	srv := serve(t, root)
	d := p.layer.Digest.String()

	for _, path := range []string{
		"/v2/acme/../str/blobs/" + d,
		"/v2/%2e%2e/blobs/" + d,
		"/v2/%2e%2e/%2e%2e/blobs/" + d,
		"/v2/Acme/str/manifests/v1",
		"/v2//acme/manifests/v1",
		"/v2/acme/str//manifests/v1",
		"/v2/acme/./str/manifests/v1",
		"/v2/acme%2f..%2fstr/manifests/v1",
		"/v2/" + strings.ReplaceAll(filepath.ToSlash(root), "/", "%2f") + "/acme/str/manifests/v1",
		"/v2/acme/str/tags/list/../../../tags/list",
		"/v2/-acme/tags/list",
	} {
		resp, body := do(t, http.MethodGet, srv.URL+path)
		wantError(t, path, resp, body, http.StatusBadRequest, "NAME_INVALID")
	}
	for _, path := range []string{
		"/v2/nobody/here/manifests/v1",
		"/v2/acme/manifests/v1",
		"/v2/acme/tags/list",
		"/v2/acme/str/blobs/manifests/v1",
		"/v2/acme/str/blobs/sha256/tags/list",
		"/v2/acme/str/manifests/v1/extra",
		"/v2/acme/str",
	} {
		resp, body := do(t, http.MethodGet, srv.URL+path)
		wantError(t, path, resp, body, http.StatusNotFound, "NAME_UNKNOWN")
	}

	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		pushPack(t, outside, "secret", []byte("not yours"), "v1")
		if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(root, "acme", "ext")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/v2/acme/ext/manifests/v1", "/v2/out/secret/manifests/v1", "/v2/out/secret/tags/list"} {
			resp, body := do(t, http.MethodGet, srv.URL+path)
			wantError(t, path, resp, body, http.StatusNotFound, "NAME_UNKNOWN")
		}
	}
}

func TestABadDigestIs400AndAnUnnamedBlobIs404(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("the layer"), "v1")
	srv := serve(t, root)
	base := srv.URL + "/v2/acme/str"

	for _, path := range []string{
		"/blobs/sha512:" + strings.Repeat("ab", 64),
		"/blobs/sha256:ABC",
		"/blobs/sha256:" + strings.ToUpper(p.layer.Digest.Encoded()),
		"/blobs/" + p.layer.Digest.Encoded(),
		"/blobs/",
		"/manifests/sha512:" + strings.Repeat("ab", 64),
		"/manifests/sha256:ABC",
	} {
		resp, body := do(t, http.MethodGet, base+path)
		wantError(t, path, resp, body, http.StatusBadRequest, "DIGEST_INVALID")
	}

	stray := []byte("a blob no manifest names")
	strayDigest := digest.FromBytes(stray)
	if err := os.WriteFile(filepath.Join(p.dir, "blobs", "sha256", strayDigest.Encoded()), stray, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []digest.Digest{strayDigest, digest.FromString("absent")} {
		resp, body := do(t, http.MethodGet, base+"/blobs/"+d.String())
		wantError(t, d.String(), resp, body, http.StatusNotFound, "BLOB_UNKNOWN")
	}

	for _, c := range []struct {
		what string
		desc ocispec.Descriptor
		want []byte
	}{
		{"config", p.config, p.configBytes},
		{"layer", p.layer, p.layerBytes},
		{"manifest", p.manifest, p.manifestBytes},
	} {
		resp, body := do(t, http.MethodGet, base+"/blobs/"+c.desc.Digest.String())
		if resp.StatusCode != http.StatusOK || !bytes.Equal(body, c.want) {
			t.Errorf("%s: %d %q, want 200 %q", c.what, resp.StatusCode, body, c.want)
		}
		wantBlobHeaders(t, c.what, resp, c.desc)
	}

	resp, body := do(t, http.MethodHead, base+"/blobs/"+p.layer.Digest.String())
	if resp.StatusCode != http.StatusOK || len(body) != 0 {
		t.Errorf("HEAD layer: %d %q, want 200 and no body", resp.StatusCode, body)
	}
	wantBlobHeaders(t, "HEAD layer", resp, p.layer)
}

func wantBlobHeaders(t *testing.T, what string, resp *http.Response, desc ocispec.Descriptor) {
	t.Helper()
	if ct := resp.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("%s: Content-Type %q, want application/octet-stream", what, ct)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.FormatInt(desc.Size, 10) {
		t.Errorf("%s: Content-Length %q, want %d", what, cl, desc.Size)
	}
	if got := resp.Header.Get("Docker-Content-Digest"); got != desc.Digest.String() {
		t.Errorf("%s: Docker-Content-Digest %q, want %s", what, got, desc.Digest)
	}
}

func TestManifestsCarryTheirMediaTypeAndDigest(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	srv := serve(t, root)
	base := srv.URL + "/v2/acme/str/manifests/"

	for _, ref := range []string{"v1", p.manifest.Digest.String()} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			resp, body := do(t, method, base+ref)
			what := method + " " + ref
			want := p.manifestBytes
			if method == http.MethodHead {
				want = nil
			}
			if resp.StatusCode != http.StatusOK || !bytes.Equal(body, want) {
				t.Errorf("%s: %d %q, want 200 %q", what, resp.StatusCode, body, want)
			}
			if ct := resp.Header.Get("Content-Type"); ct != ocispec.MediaTypeImageManifest {
				t.Errorf("%s: Content-Type %q, want %s", what, ct, ocispec.MediaTypeImageManifest)
			}
			if got := resp.Header.Get("Docker-Content-Digest"); got != p.manifest.Digest.String() {
				t.Errorf("%s: Docker-Content-Digest %q, want %s", what, got, p.manifest.Digest)
			}
			if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(p.manifestBytes)) {
				t.Errorf("%s: Content-Length %q, want %d", what, cl, len(p.manifestBytes))
			}
		}
	}
	for _, ref := range []string{"nope", p.layer.Digest.String(), p.config.Digest.String(), ".v1", ""} {
		resp, body := do(t, http.MethodGet, base+ref)
		wantError(t, ref, resp, body, http.StatusNotFound, "MANIFEST_UNKNOWN")
	}
}

func TestARangeHeaderGetsTheWholeBlob(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("every byte of it"), "v1")
	srv := serve(t, root)
	resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/blobs/"+p.layer.Digest.String(), "Range", "bytes=0-1")
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, p.layerBytes) {
		t.Errorf("Range bytes=0-1: %d %q, want 200 %q", resp.StatusCode, body, p.layerBytes)
	}
}

func TestALongNameIs400Fast(t *testing.T) {
	root := t.TempDir()
	pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	h := registry.Handler(root)
	get := func(name string) (*httptest.ResponseRecorder, time.Duration) {
		req := httptest.NewRequest(http.MethodGet, "/v2/"+name+"/manifests/v1", nil)
		rec := httptest.NewRecorder()
		start := time.Now()
		h.ServeHTTP(rec, req)
		return rec, time.Since(start)
	}
	segments := func(n int) string { return strings.TrimSuffix(strings.Repeat("a/", n), "/") }

	for _, c := range []struct {
		what string
		name string
	}{
		{"256 bytes", strings.Repeat("a", 256)},
		{"17 segments", segments(17)},
		{"10,000 segments", segments(10000)},
	} {
		rec, took := get(c.name)
		resp := rec.Result()
		wantError(t, c.what, resp, rec.Body.Bytes(), http.StatusBadRequest, "NAME_INVALID")
		if took > 50*time.Millisecond {
			t.Errorf("%s: answered in %v, want 50 ms or less", c.what, took)
		}
	}
	for _, c := range []struct {
		what string
		name string
	}{
		{"255 bytes", strings.Repeat("a", 255)},
		{"16 segments", segments(16)},
	} {
		rec, _ := get(c.name)
		wantError(t, c.what, rec.Result(), rec.Body.Bytes(), http.StatusNotFound, "NAME_UNKNOWN")
	}
}

// oras-go rewrites index.json in place on every Tag, so a reader can
// find it empty or cut short; the tag v1 exists the whole time.
func TestAPullRacingAPushNeverMisses(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	srv := serve(t, root)
	if resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/manifests/v1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("first request: %d %s", resp.StatusCode, body)
	}

	ctx := context.Background()
	stop := make(chan struct{})
	var pusher sync.WaitGroup
	pusher.Add(1)
	go func() {
		defer pusher.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// A few names, so index.json stays small and each rewrite quick.
			p.store.Tag(ctx, p.manifest, fmt.Sprintf("t%d", i%8))
		}
	}()
	var mu sync.Mutex
	misses := map[string]int{}
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for range 100 {
				for _, path := range []string{"/manifests/v1", "/blobs/" + p.layer.Digest.String(), "/tags/list"} {
					resp, err := http.Get(srv.URL + "/v2/acme/str" + path)
					if err != nil {
						mu.Lock()
						misses[path+" "+err.Error()]++
						mu.Unlock()
						continue
					}
					body, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
						mu.Lock()
						misses[path+" "+resp.Status+" "+string(body)]++
						mu.Unlock()
					}
				}
			}
		}()
	}
	readers.Wait()
	close(stop)
	pusher.Wait()
	if len(misses) != 0 {
		t.Errorf("requests that missed while index.json was rewritten: %v", misses)
	}
}

func TestAnInternalErrorNamesNoPath(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	missing := filepath.Join(t.TempDir(), "no-such-root")
	srv := serve(t, missing)
	resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/manifests/v1")
	wantError(t, "missing root", resp, body, http.StatusInternalServerError, "UNKNOWN")
	if strings.Contains(string(body), missing) || strings.Contains(string(body), "no-such-root") {
		t.Errorf("the 500 body names the root: %s", body)
	}
	if !strings.Contains(logged.String(), "no-such-root") {
		t.Errorf("the log does not name the cause: %q", logged.String())
	}

	if runtime.GOOS == "windows" {
		return
	}
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	outside := filepath.Join(t.TempDir(), "layer")
	if err := os.WriteFile(outside, p.layerBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(p.dir, "blobs", "sha256", p.layer.Digest.Encoded())
	if err := os.Remove(blob); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, blob); err != nil {
		t.Fatal(err)
	}
	srv = serve(t, root)
	resp, body = do(t, http.MethodGet, srv.URL+"/v2/acme/str/blobs/"+p.layer.Digest.String())
	wantError(t, "a layer symlinked out of the root", resp, body, http.StatusNotFound, "BLOB_UNKNOWN")
}

func TestADeletedIndexIs404(t *testing.T) {
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	srv := serve(t, root)
	if resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/manifests/v1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("first request: %d %s", resp.StatusCode, body)
	}
	if err := os.Remove(filepath.Join(p.dir, "index.json")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/manifests/v1", "/blobs/" + p.layer.Digest.String(), "/tags/list"} {
		resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str"+path)
		wantError(t, "after index.json went: "+path, resp, body, http.StatusNotFound, "NAME_UNKNOWN")
	}
}

func TestASymlinkedAliasSharesTheLastGoodIndex(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	if err := os.Symlink(filepath.Join("acme", "str"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	srv := serve(t, root)
	if resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/manifests/v1"); resp.StatusCode != http.StatusOK {
		t.Fatalf("first request: %d %s", resp.StatusCode, body)
	}
	if err := os.WriteFile(filepath.Join(p.dir, "index.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	resp, body := do(t, http.MethodGet, srv.URL+"/v2/alias/manifests/v1")
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, p.manifestBytes) {
		t.Errorf("the alias, first asked after index.json broke: %d %s, want 200 and the manifest", resp.StatusCode, body)
	}
}

func TestAnInPlaceRewriteOfTheSameSizeAndTimeIsSeen(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "android", "darwin", "ios", "freebsd", "netbsd":
	default:
		t.Skip("only the modification time and size are compared here")
	}
	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "aa")
	srv := serve(t, root)
	tags := func() string {
		resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/tags/list")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tags/list: %d %s", resp.StatusCode, body)
		}
		return string(body)
	}
	if got := tags(); !strings.Contains(got, `["aa"]`) {
		t.Fatalf("tags before: %s", got)
	}
	index := filepath.Join(p.dir, "index.json")
	old, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	renamed := bytes.Replace(old, []byte(`:"aa"`), []byte(`:"bb"`), 1)
	if bytes.Equal(renamed, old) {
		t.Fatalf("index.json names no tag aa: %s", old)
	}
	if err := os.WriteFile(index, renamed, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(index, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := tags(); !strings.Contains(got, `["bb"]`) {
		t.Errorf("tags after a rewrite with the same size and modification time: %s, want [\"bb\"]", got)
	}
}

func TestAPersistentlyCorruptIndexIsLoggedOncePerChange(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	root := t.TempDir()
	p := pushPack(t, root, "acme/str", []byte("wasm"), "v1")
	srv := serve(t, root)
	get := func() {
		t.Helper()
		resp, body := do(t, http.MethodGet, srv.URL+"/v2/acme/str/manifests/v1")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("manifests/v1: %d %s", resp.StatusCode, body)
		}
	}
	lines := func() int { return strings.Count(logged.String(), "last good copy") }
	get()
	index := filepath.Join(p.dir, "index.json")
	for i, bad := range []string{"{", "{not json"} {
		if err := os.WriteFile(index, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		for range 4 {
			get()
		}
		if got := lines(); got != i+1 {
			t.Errorf("after corrupt index %d: %d log lines, want %d:\n%s", i+1, got, i+1, logged.String())
		}
	}
}
