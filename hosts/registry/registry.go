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
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing/fstest"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/errdef"
)

// The write deadline of a response (writeTime): writeFloor, plus a
// blob's size at writeRate bytes a second, at most maxWriteTime. A
// client that reads a blob at writeRate or faster never meets it.
// Tests change writeFloor and writeRate.
var (
	writeFloor = time.Minute
	writeRate  = int64(64 << 10)
)

const maxWriteTime = 24 * time.Hour

func writeTime(size int64) time.Duration {
	d := writeFloor + time.Duration(float64(size)/float64(writeRate)*float64(time.Second))
	if d < writeFloor || d > maxWriteTime {
		return maxWriteTime
	}
	return d
}

// The file system calls the handler makes on a layout; tests replace
// them to inject I/O errors.
var (
	openSub   = (*os.Root).OpenRoot
	statIn    = (*os.Root).Stat
	readIndex = func(dir *os.Root) ([]byte, error) { return fs.ReadFile(dir.FS(), ocispec.ImageIndexFile) }
)

const (
	// maxNameBytes is the distribution clients' limit on a repository
	// name; maxNameSegments bounds the directories one name walks.
	maxNameBytes    = 255
	maxNameSegments = 16

	// loadTries and loadRetry bound how long a layout that has never
	// opened is read again before it is NAME_UNKNOWN.
	loadTries = 3
	loadRetry = 5 * time.Millisecond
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
// Allow: GET, HEAD otherwise), and checks a name and a digest before it
// touches the disk. A name is at most 255 bytes and 16 segments, else
// 400 NAME_INVALID.
//
// A name resolves one directory at a time through os.OpenRoot(root), so
// no symlink leads out of root, and a symlink in a name resolves only
// inside the directory that holds it. A layout's store is opened per
// request, so a push shows up without a restart. The handler keeps each
// layout directory's last index.json that opened, keyed by the
// directory itself (so every name that resolves to it shares the
// entry), and reads the file again only when its stamp changes: the
// modification time and size, plus the inode and change time where
// stamp_linux.go or stamp_bsd.go reads them. When a new index.json that
// exists does not read or parse (oras-go rewrites it in place, so a
// reader can find it cut short), the last good one serves, and a file
// that stays broken is logged once per change. An index.json that no
// longer exists is NAME_UNKNOWN and drops the entry, and so does a name
// whose layout directory no longer opens. An entry also keeps its
// directory's own stamp (its change time, or its real path where
// stamp_other.go applies): a directory made again in its place, on a
// recycled inode, drops the entry rather than serve the old layout's
// index.json.
//
// A blob or a manifest by digest is served only when the layout's
// index.json reaches it: one of its descriptors, or recursively a
// content.Successors of one. The bytes of a blob are sent as they are on
// disk, not hashed again: the client checks the digest and the size,
// and the root belongs to the publisher.
//
// Each response sets its own write deadline through
// http.ResponseController, in place of any WriteTimeout of the server:
// one minute, and for a blob one minute plus a second for each 64 KiB of
// its size (at most 24 h). A client that reads at 64 KiB/s or faster
// gets the whole blob; one that stalls is cut off, which frees the
// request's goroutine and the blob's file. A ResponseWriter with no
// deadline support gets none.
//
// Every response carries Docker-Distribution-API-Version: registry/2.0
// and no CORS header; Range is ignored. A 500 says only "internal
// error"; its cause goes to the log package's output.
func Handler(root string) http.Handler {
	return &handler{root: root, good: map[string]goodIndex{}, names: map[string]string{}}
}

type handler struct {
	root  string
	mu    sync.Mutex
	good  map[string]goodIndex // by dirIdentity's key: the last index.json that opened
	names map[string]string    // by request name: the key it last loaded
}

// stamp is what tells one state of index.json from the next.
type stamp struct {
	mod   int64 // modification time, in nanoseconds
	size  int64
	extra [3]int64 // fileExtra's
}

func stampOf(fi fs.FileInfo) stamp {
	return stamp{mod: fi.ModTime().UnixNano(), size: fi.Size(), extra: fileExtra(fi)}
}

// goodIndex is an index.json that opened, with the stamp the file had
// just before it was read, and the stamp of the broken file last served
// in its place.
type goodIndex struct {
	dir    string // dirIdentity's stamp of the layout directory
	stamp  stamp
	data   []byte
	bad    stamp
	badSet bool // bad holds a stamp
	logged bool // the file at bad was logged
}

type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.code + ": " + e.message }

func fail(status int, code, format string, args ...any) *apiError {
	return &apiError{status: status, code: code, message: fmt.Sprintf(format, args...)}
}

// writeBy sets the write deadline of the response w to d from now. A
// ResponseWriter that has no deadline (an httptest.ResponseRecorder)
// is written with none.
func writeBy(w http.ResponseWriter, d time.Duration) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	writeBy(w, writeFloor)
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
		log.Printf("gooey-registry: %s %s: %v", r.Method, r.URL.Path, err)
		ae = fail(http.StatusInternalServerError, "UNKNOWN", "internal error")
	}
	type entry struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	writeJSON(w, r, ae.status, struct {
		Errors []entry `json:"errors"`
	}{[]entry{{ae.code, ae.message}}})
}

func (h *handler) route(w http.ResponseWriter, r *http.Request) error {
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
	if len(name) > maxNameBytes || strings.Count(name, "/") >= maxNameSegments {
		return fail(http.StatusBadRequest, "NAME_INVALID", "repository name is longer than %d bytes or %d segments", maxNameBytes, maxNameSegments)
	}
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
	index ocispec.Index
}

func (l *layout) Close() error { return l.root.Close() }

// Fetch opens a blob of the layout. A blob that cannot be opened (it
// is missing, or os.Root refuses it) is errdef.ErrNotFound.
func (l *layout) Fetch(ctx context.Context, d ocispec.Descriptor) (io.ReadCloser, error) {
	rc, err := l.store.Fetch(ctx, d)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errdef.ErrNotFound, err)
	}
	return rc, nil
}

// open resolves a checked name to its layout, one segment at a time. A
// proper prefix that holds an oci-layout file crosses into a layout, and
// a final directory without one is no layout: both are NAME_UNKNOWN, as
// is a directory that does not exist (the walk stops there), a path
// os.Root refuses, and a layout that does not open. Only a layout found
// gone (gone and notADirectory tell it) drops its cache entry, and
// never during a request whose context has ended: a transient error or
// a client that left keeps the last good index.json for the next
// request.
func (h *handler) open(ctx context.Context, name string) (*layout, error) {
	unknown := fail(http.StatusNotFound, "NAME_UNKNOWN", "repository %q is not known", name)
	dir, err := os.OpenRoot(h.root)
	if err != nil {
		return nil, err
	}
	segs := strings.Split(name, "/")
	for i, seg := range segs {
		next, err := openSub(dir, seg)
		if err != nil {
			// os.Root's "not a directory" is no syscall.ENOTDIR, so ask.
			isGone := gone(err) || notADirectory(dir, seg)
			dir.Close()
			h.forgetIf(ctx, name, isGone)
			return nil, unknown
		}
		dir.Close()
		dir = next
		_, err = statIn(dir, ocispec.ImageLayoutFile)
		isLast := i == len(segs)-1
		switch {
		case err == nil && !isLast: // crosses into a layout
			dir.Close()
			return nil, unknown
		case err != nil && isLast:
			dir.Close()
			h.forgetIf(ctx, name, gone(err))
			return nil, unknown
		}
	}
	key, dirStamp, err := dirIdentity(dir, filepath.Join(h.root, filepath.FromSlash(name)))
	if err != nil {
		key, dirStamp = "name "+name, ""
	}
	l, err := h.load(ctx, key, dirStamp, name, dir)
	if err != nil {
		dir.Close()
		h.forgetIf(ctx, name, gone(err))
		return nil, unknown
	}
	h.mu.Lock()
	h.names[name] = key
	h.mu.Unlock()
	return l, nil
}

// gone reports whether err says a file or directory of the layout does
// not exist.
func gone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// notADirectory reports whether seg, in dir, is there and is not a
// directory.
func notADirectory(dir *os.Root, seg string) bool {
	fi, err := statIn(dir, seg)
	return err == nil && !fi.IsDir()
}

// forgetIf drops the cache entry name last loaded when isGone says the
// layout is gone and the request is still live.
func (h *handler) forgetIf(ctx context.Context, name string, isGone bool) {
	if ctx.Err() != nil || !isGone {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if key, ok := h.names[name]; ok {
		delete(h.good, key)
		delete(h.names, name)
	}
}

// errNotLoaded is load's answer when index.json is there but did not
// open and no last good copy stands in for it.
var errNotLoaded = errors.New("index.json did not open")

// load opens the store of the layout in dir, whose cache entry is key
// and whose own stamp is dirStamp; an entry kept for another dirStamp is
// dropped first. It reads index.json only when the file's stamp differs
// from the last good one's. When the file exists and does not read or
// parse, the last good one serves. When it does not exist, load returns
// that error, which gone reports, and open drops the entry. With no last
// good one, it reads the file up to loadTries times, loadRetry apart, so
// a first request during a push usually finds it whole; a cold cache
// that finds it torn on every try is errNotLoaded, which no reader of a
// file rewritten in place can avoid. index.json is read once per try:
// the store reads the same bytes. The store is opened without the
// request's cancel, so a client that leaves cannot make a good read
// look like a broken one.
func (h *handler) load(ctx context.Context, key, dirStamp, name string, dir *os.Root) (*layout, error) {
	h.mu.Lock()
	last, haveLast := h.good[key]
	if haveLast && last.dir != dirStamp {
		delete(h.good, key)
		haveLast = false
	}
	h.mu.Unlock()
	octx := context.WithoutCancel(ctx)
	for try := 1; ; try++ {
		var now stamp
		info, err := statIn(dir, ocispec.ImageIndexFile)
		if err == nil {
			now = stampOf(info)
			if haveLast && now == last.stamp {
				return openWith(octx, dir, last.data)
			}
			var data []byte
			if data, err = readIndex(dir); err == nil {
				var l *layout
				if l, err = openWith(octx, dir, data); err == nil {
					// Stamped before the read: when the file changed in
					// between, the next request reads it again.
					h.mu.Lock()
					h.good[key] = goodIndex{dir: dirStamp, stamp: now, data: data}
					h.mu.Unlock()
					return l, nil
				}
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if haveLast {
			h.noteBroken(key, name, now, err)
			return openWith(octx, dir, last.data)
		}
		if try == loadTries {
			return nil, errNotLoaded
		}
		select {
		case <-ctx.Done():
			return nil, errNotLoaded
		case <-time.After(loadRetry):
		}
	}
}

// noteBroken records that the index.json at now did not open and the
// last good copy served instead. It logs the second time it sees one
// stamp, and only once per stamp: a push's torn file is seen once and
// then replaced, and a file that stays broken is logged once.
func (h *handler) noteBroken(key, name string, now stamp, cause error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.good[key]
	if !ok {
		return
	}
	switch {
	case !e.badSet || e.bad != now:
		e.bad, e.badSet, e.logged = now, true, false
	case !e.logged:
		log.Printf("gooey-registry: %s: index.json does not open (%v); serving its last good copy", name, cause)
		e.logged = true
	}
	h.good[key] = e
}

// openWith opens the store of the layout in dir with index as its
// index.json.
func openWith(ctx context.Context, dir *os.Root, index []byte) (*layout, error) {
	var ix ocispec.Index
	if err := json.Unmarshal(index, &ix); err != nil {
		return nil, err
	}
	store, err := oci.NewFromFS(ctx, indexFS{FS: dir.FS(), index: index})
	if err != nil {
		return nil, err
	}
	return &layout{root: dir, store: store, index: ix}, nil
}

// indexFS is a layout's files with index.json replaced by index.
type indexFS struct {
	fs.FS
	index []byte
}

func (f indexFS) Open(name string) (fs.File, error) {
	if name == ocispec.ImageIndexFile {
		return fstest.MapFS{name: {Data: f.index}}.Open(name)
	}
	return f.FS.Open(name)
}

// reachable returns every descriptor the layout's index.json reaches,
// by digest: its own descriptors and, recursively, their
// content.Successors. A descriptor whose content does not open is kept
// and not walked, as the store's own indexing does.
func (l *layout) reachable(ctx context.Context) (map[digest.Digest][]ocispec.Descriptor, error) {
	seen := map[digest.Digest][]ocispec.Descriptor{}
	var visit func(ocispec.Descriptor) error
	visit = func(d ocispec.Descriptor) error {
		for _, s := range seen[d.Digest] {
			if s.MediaType == d.MediaType {
				return nil
			}
		}
		seen[d.Digest] = append(seen[d.Digest], ocispec.Descriptor{MediaType: d.MediaType, Digest: d.Digest, Size: d.Size})
		succ, err := content.Successors(ctx, l, d)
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
	for _, d := range l.index.Manifests {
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

func (h *handler) manifest(w http.ResponseWriter, r *http.Request, name, ref string) error {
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
	b, err := content.FetchAll(ctx, l, desc)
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

func (h *handler) blob(w http.ResponseWriter, r *http.Request, name, ref string) error {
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
	rc, err := l.Fetch(ctx, desc)
	if err != nil {
		return unknown
	}
	defer rc.Close()
	hdr := w.Header()
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Length", strconv.FormatInt(desc.Size, 10))
	hdr.Set("Docker-Content-Digest", desc.Digest.String())
	writeBy(w, writeTime(desc.Size))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		io.CopyN(w, rc, desc.Size)
	}
	return nil
}

func (h *handler) tags(w http.ResponseWriter, r *http.Request, name string) error {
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
