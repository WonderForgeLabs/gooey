// Package web is the player's view of gooey:host/net: an
// http.RoundTripper for the net handler namespace that asks the host for
// each request. The host sends it and decides what it may reach
// (hosts/rust/gooey-host/src/net.rs); this side adds the hosts the page
// declares, in Hosts on the net namespace's <Package>. It has no
// WebAssembly in it, so it tests natively.
package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Host is the import: Start sends a request and returns its number, and
// Take is its answer, empty while there is none.
type Host struct {
	Start func(request string) uint32
	Take  func(id uint32) []string
}

// poll is how often a waiting request looks for its answer. The wait is a
// sleep, so the page runs on.
const poll = 15 * time.Millisecond

// Transport sends requests through Host for a page that declares Hosts.
type Transport struct {
	Host  Host
	Hosts []string
}

type answer struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
	Error  string `json:"error"`
}

// RoundTrip sends r, a GET with no body, and waits for its answer. The
// host follows the redirects.
func (t *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet || r.Body != nil && r.Body != http.NoBody {
		return nil, fmt.Errorf("a page sends GET requests only, not %s", r.Method)
	}
	hosts := t.Hosts
	if hosts == nil {
		hosts = []string{}
	}
	req, err := json.Marshal(map[string]any{"url": r.URL.String(), "hosts": hosts})
	if err != nil {
		return nil, err
	}
	id := t.Host.Start(string(req))
	for {
		if got := t.Host.Take(id); len(got) > 0 {
			var a answer
			if err := json.Unmarshal([]byte(got[0]), &a); err != nil {
				return nil, fmt.Errorf("the host's answer does not read: %w", err)
			}
			if a.Error != "" {
				return nil, errors.New(a.Error)
			}
			return &http.Response{
				Status:     strings.TrimSpace(fmt.Sprintf("%d %s", a.Status, http.StatusText(a.Status))),
				StatusCode: a.Status,
				Proto:      "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
				Header:        http.Header{},
				Body:          io.NopCloser(strings.NewReader(a.Body)),
				ContentLength: int64(len(a.Body)),
				Request:       r,
			}, nil
		}
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(poll):
		}
	}
}
