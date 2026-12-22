// Package registry serves Gooey packs over the read-only OCI
// distribution API (docs/specs/2026-12-22-gooey-pack-registry.md): GET
// and HEAD on /v2/, and on each name's manifests, blobs and tags/list,
// from a root that holds one OCI image layout per name, as
// `oras push --oci-layout` writes them. It accepts no writes.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/errdef"
)

var (
	// nameRe is markup's repository rule for a gooey:// Source (reason 5
	// of the gooey:// row in docs/plans/2026-12-22-gooey-pack-registry.md
	// Task 0). It admits no empty, "." or ".." segment and no leading
	// "/", so a name that matches stays below the root by its text alone.
	nameRe   = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
	digestRe = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	tagRe    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	countRe  = regexp.MustCompile(`^[0-9]+$`)
)

// Handler serves the layouts under root, one per name at <root>/<name>,
// read-only; mount it at /v2/. It answers only GET and HEAD (405 with
// Allow: GET, HEAD otherwise), checks a name and a digest before it
// touches the disk, resolves a name only through os.OpenRoot(root), so
// no symlink leads out of root, and opens the layout's store per
// request, so a push shows up without a restart. A blob or a manifest
// by digest is served only when the layout's index.json reaches it: one
// of its descriptors, or recursively a content.Successors of one. Every
// response carries Docker-Distribution-API-Version: registry/2.0 and no
// CORS header; Range is ignored.
func Handler(root string) http.Handler {
	return handler{root: root}
}

type handler struct{ root string }

type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.code + ": " + e.message }

func fail(status int, code, format string, args ...any) *apiError {
	return &apiError{status: status, code: code, message: fmt.Sprintf(format, args...)}
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
	var err error
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		err = fail(http.StatusMethodNotAllowed, "UNSUPPORTED", "method %s is not supported; this registry is read-only", r.Method)
	} else {
		err = h.route(w, r)
	}
	if err == nil {
		return
	}
	var ae *apiError
	if !errors.As(err, &ae) {
		ae = fail(http.StatusInternalServerError, "UNKNOWN", "%v", err)
	}
	type entry struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	writeJSON(w, r, ae.status, struct {
		Errors []entry `json:"errors"`
	}{[]entry{{ae.code, ae.message}}})
}

func (h handler) route(w http.ResponseWriter, r *http.Request) error {
	p := r.URL.Path
	if p == "/v2/" {
		writeJSON(w, r, http.StatusOK, struct{}{})
		return nil
	}
	rest, ok := strings.CutPrefix(p, "/v2/")
	if !ok {
		return fail(http.StatusNotFound, "NAME_UNKNOWN", "no route for %q", p)
	}
	if name, ok := strings.CutSuffix(rest, "/tags/list"); ok {
		return h.tags(w, r, name)
	}
	m := strings.LastIndex(rest, "/manifests/")
	b := strings.LastIndex(rest, "/blobs/")
	var name, ref string
	switch {
	case m < 0 && b < 0:
		return fail(http.StatusNotFound, "NAME_UNKNOWN", "no route for %q", p)
	case m > b:
		name, ref = rest[:m], rest[m+len("/manifests/"):]
	default:
		name, ref = rest[:b], rest[b+len("/blobs/"):]
	}
	if strings.Contains(ref, "/") {
		return fail(http.StatusNotFound, "NAME_UNKNOWN", "no route for %q", p)
	}
	if err := checkName(name); err != nil {
		return err
	}
	if m > b {
		return h.manifest(w, r, name, ref)
	}
	return h.blob(w, r, name, ref)
}

func checkName(name string) error {
	if !nameRe.MatchString(name) {
		return fail(http.StatusBadRequest, "NAME_INVALID", "repository %q is not lowercase segments of letters and digits joined by \"/\", with \".\", \"_\" or \"-\" inside a segment", name)
	}
	return nil
}

func checkDigest(ref string) error {
	if !digestRe.MatchString(ref) {
		return fail(http.StatusBadRequest, "DIGEST_INVALID", "digest %q is not sha256: and 64 lowercase hex digits", ref)
	}
	return nil
}

// layout is one name's OCI image layout, opened for one request.
type layout struct {
	root  *os.Root
	store *oci.ReadOnlyStore
	fsys  fs.FS
}

func (l *layout) Close() error { return l.root.Close() }

// open resolves a checked name to its layout. A name with a proper
// prefix that holds an oci-layout file crosses into a layout, and a
// final directory without one is no layout: both are NAME_UNKNOWN, as
// is a path os.Root refuses (a symlink out of root among them) and a
// layout oci.NewFromFS refuses.
func (h handler) open(ctx context.Context, name string) (*layout, error) {
	unknown := fail(http.StatusNotFound, "NAME_UNKNOWN", "repository %q is not known", name)
	top, err := os.OpenRoot(h.root)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	segs := strings.Split(name, "/")
	for i := 1; i < len(segs); i++ {
		if _, err := top.Stat(path.Join(path.Join(segs[:i]...), ocispec.ImageLayoutFile)); err == nil {
			return nil, unknown
		}
	}
	sub, err := top.OpenRoot(name)
	if err != nil {
		return nil, unknown
	}
	if _, err := sub.Stat(ocispec.ImageLayoutFile); err != nil {
		sub.Close()
		return nil, unknown
	}
	fsys := sub.FS()
	store, err := oci.NewFromFS(ctx, fsys)
	if err != nil {
		sub.Close()
		return nil, unknown
	}
	return &layout{root: sub, store: store, fsys: fsys}, nil
}

// reachable returns every descriptor the layout's index.json reaches,
// by digest: its own descriptors and, recursively, their
// content.Successors. A descriptor whose content is missing is kept
// and not walked, as the store's own indexing does.
func (l *layout) reachable(ctx context.Context) (map[digest.Digest][]ocispec.Descriptor, error) {
	b, err := fs.ReadFile(l.fsys, ocispec.ImageIndexFile)
	if err != nil {
		return nil, err
	}
	var index ocispec.Index
	if err := json.Unmarshal(b, &index); err != nil {
		return nil, err
	}
	seen := map[digest.Digest][]ocispec.Descriptor{}
	var visit func(ocispec.Descriptor) error
	visit = func(d ocispec.Descriptor) error {
		for _, s := range seen[d.Digest] {
			if s.MediaType == d.MediaType {
				return nil
			}
		}
		seen[d.Digest] = append(seen[d.Digest], ocispec.Descriptor{MediaType: d.MediaType, Digest: d.Digest, Size: d.Size})
		succ, err := content.Successors(ctx, l.store, d)
		if errors.Is(err, errdef.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, s := range succ {
			if err := visit(s); err != nil {
				return err
			}
		}
		return nil
	}
	for _, d := range index.Manifests {
		if err := visit(d); err != nil {
			return nil, err
		}
	}
	return seen, nil
}

func isManifest(mediaType string) bool {
	switch mediaType {
	case ocispec.MediaTypeImageManifest, ocispec.MediaTypeImageIndex,
		"application/vnd.docker.distribution.manifest.v2+json",
		"application/vnd.docker.distribution.manifest.list.v2+json":
		return true
	}
	return false
}

func (h handler) manifest(w http.ResponseWriter, r *http.Request, name, ref string) error {
	unknown := fail(http.StatusNotFound, "MANIFEST_UNKNOWN", "manifest %q is not known in %q", ref, name)
	byDigest := strings.Contains(ref, ":")
	if byDigest {
		if err := checkDigest(ref); err != nil {
			return err
		}
	} else if !tagRe.MatchString(ref) {
		return unknown
	}
	ctx := r.Context()
	l, err := h.open(ctx, name)
	if err != nil {
		return err
	}
	defer l.Close()

	var desc ocispec.Descriptor
	found := false
	if byDigest {
		reach, err := l.reachable(ctx)
		if err != nil {
			return err
		}
		for _, d := range reach[digest.Digest(ref)] {
			if isManifest(d.MediaType) {
				desc, found = d, true
				break
			}
		}
	} else if d, err := l.store.Resolve(ctx, ref); err == nil && isManifest(d.MediaType) {
		desc, found = d, true
	}
	if !found {
		return unknown
	}
	b, err := content.FetchAll(ctx, l.store, desc)
	if errors.Is(err, errdef.ErrNotFound) {
		return unknown
	}
	if err != nil {
		return err
	}
	hdr := w.Header()
	hdr.Set("Content-Type", desc.MediaType)
	hdr.Set("Content-Length", strconv.Itoa(len(b)))
	hdr.Set("Docker-Content-Digest", desc.Digest.String())
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(b)
	}
	return nil
}

func (h handler) blob(w http.ResponseWriter, r *http.Request, name, ref string) error {
	if err := checkDigest(ref); err != nil {
		return err
	}
	unknown := fail(http.StatusNotFound, "BLOB_UNKNOWN", "blob %q is not named by a manifest in %q", ref, name)
	ctx := r.Context()
	l, err := h.open(ctx, name)
	if err != nil {
		return err
	}
	defer l.Close()
	reach, err := l.reachable(ctx)
	if err != nil {
		return err
	}
	descs := reach[digest.Digest(ref)]
	if len(descs) == 0 {
		return unknown
	}
	desc := descs[0]
	rc, err := l.store.Fetch(ctx, desc)
	if errors.Is(err, errdef.ErrNotFound) {
		return unknown
	}
	if err != nil {
		return err
	}
	defer rc.Close()
	hdr := w.Header()
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Length", strconv.FormatInt(desc.Size, 10))
	hdr.Set("Docker-Content-Digest", desc.Digest.String())
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		io.CopyN(w, rc, desc.Size)
	}
	return nil
}

func (h handler) tags(w http.ResponseWriter, r *http.Request, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	q := r.URL.Query()
	n := -1
	if q.Has("n") {
		s := q.Get("n")
		v, err := strconv.Atoi(s)
		if !countRe.MatchString(s) || err != nil {
			return fail(http.StatusBadRequest, "PAGINATION_NUMBER_INVALID", "n %q is not a non-negative integer", s)
		}
		n = v
	}
	ctx := r.Context()
	l, err := h.open(ctx, name)
	if err != nil {
		return err
	}
	defer l.Close()
	tags := []string{}
	if err := l.store.Tags(ctx, q.Get("last"), func(page []string) error {
		tags = append(tags, page...)
		return nil
	}); err != nil {
		return err
	}
	if n >= 0 && len(tags) > n {
		tags = tags[:n]
	}
	writeJSON(w, r, http.StatusOK, struct {
		Name string   `json:"name"`
		Tags []string `json:"tags"`
	}{name, tags})
	return nil
}

// writeJSON writes v with its Content-Length, and no body on a HEAD.
func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // each v is a struct of strings, which always marshals
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json")
	hdr.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		w.Write(b)
	}
}
