package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gooeygrpc "github.com/WonderForgeLabs/gooey/grpc"
	"github.com/WonderForgeLabs/gooey/serve"
)

const markup = `<Gooey xmlns:serve="wonderforge.io/gooey/serve"><VStack>
  <TextBox Name="who" Text="{{.Who}}"/>
  <Button Name="go" Content="Go" Click="{{serve:Command ` + "`go`" + `}}"/>
</VStack></Gooey>`

type caller struct{}

// host mounts the page as a host does: under a prefix, behind a login that
// says who is asking. Only elan may use the surface.
func host(t *testing.T, p Page) http.Handler {
	t.Helper()
	resolve := func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		if id != "s" {
			return serve.Surface{}, serve.Config{}, gooeygrpc.ErrSurfaceNotFound
		}
		return serve.Surface{ID: "s", Kind: serve.KindPage, Markup: []byte(markup), Values: map[string]any{"Who": "bo"}},
			serve.Config{OnCommand: func(string, string, []string) error { return errors.New("the host's secret") }}, nil
	}
	srv := gooeygrpc.NewServeServer(resolve, func(ctx context.Context, _ string) error {
		switch ctx.Value(caller{}) {
		case "elan":
			return nil
		case "":
			return status.Error(codes.Unauthenticated, "sign in")
		}
		return errors.New("a detail of the host's")
	})
	t.Cleanup(srv.Close)
	page := http.StripPrefix("/status", Handler(srv, p))
	mux := http.NewServeMux()
	mux.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) {
		page.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), caller{}, r.Header.Get("X-User"))))
	})
	return mux
}

func post(h http.Handler, rpc, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://host.example/status/gooey.serve.v1.ServeService/"+rpc, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-User", "elan")
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const open = `{"surfaceId":"s","hello":{"client":"t","roleSetVersion":1}}`

func session(t *testing.T, h http.Handler) string {
	t.Helper()
	w := post(h, "Open", open)
	var r struct{ SessionID string }
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != 200 || r.SessionID == "" {
		t.Fatalf("Open: %d %s", w.Code, w.Body)
	}
	return r.SessionID
}

func TestABrowserOpensReadsAndActs(t *testing.T) {
	h := host(t, Page{Surface: "s"})
	id := session(t, h)
	w := post(h, "Act", `{"sessionId":"`+id+`","act":{"nodeId":"r/n:who","setValue":"cy"}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"cy"`) {
		t.Fatalf("Act: %d %s", w.Code, w.Body)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("a tree is cached: Cache-Control %q", got)
	}
	w = post(h, "Get", `{"sessionId":"`+id+`","sinceRevision":"0"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"diff"`) || !strings.Contains(w.Body.String(), `"cy"`) {
		t.Fatalf("Get: %d %s", w.Code, w.Body)
	}
}

func TestErrorsKeepTheirCodeAndNoHostDetail(t *testing.T) {
	h := host(t, Page{Surface: "s"})
	id := session(t, h)
	for _, c := range []struct {
		name, rpc, body, code, text string
		header                      []string
	}{
		{"signed out", "Open", open, "unauthenticated", "sign in", []string{"X-User", ""}},
		{"someone else", "Open", open, "permission_denied", "not permitted", []string{"X-User", "eve"}},
		{"no such surface", "Open", `{"surfaceId":"x","hello":{"roleSetVersion":1}}`, "not_found", "", nil},
		{"old client", "Open", `{"surfaceId":"s","hello":{}}`, "invalid_argument", "role set", nil},
		{"no such session", "Get", `{"sessionId":"x"}`, "failed_precondition", "call Open", nil},
		{"no such action", "Act", `{"sessionId":"` + id + `","act":{"nodeId":"r/n:go","invoke":"Fly"}}`, "invalid_argument", "Fly", nil},
		{"the host fails", "Act", `{"sessionId":"` + id + `","act":{"nodeId":"r/n:go","invoke":"Click"}}`, "internal", "", nil},
	} {
		w := post(h, c.rpc, c.body, c.header...)
		var e struct{ Code, Message string }
		json.Unmarshal(w.Body.Bytes(), &e)
		if e.Code != c.code || !strings.Contains(e.Message, c.text) {
			t.Errorf("%s: got %d %s, want code %s with %q", c.name, w.Code, w.Body, c.code, c.text)
		}
		if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "detail of the host") {
			t.Errorf("%s: the host's own error is on the wire: %s", c.name, w.Body)
		}
	}
}

func TestAnotherOriginsPageIsRefused(t *testing.T) {
	h := host(t, Page{Surface: "s"})
	for _, header := range [][]string{
		{"Sec-Fetch-Site", "cross-site"},
		{"Sec-Fetch-Site", "same-site"},
		{"Origin", "https://evil.example"},
		// The one body type a form or a plain fetch may send across origins
		// without being asked about first.
		{"Content-Type", "text/plain"},
	} {
		if w := post(h, "Open", open, header...); w.Code < 400 {
			t.Errorf("%v: got %d %s", header, w.Code, w.Body)
		}
	}
	if w := post(h, "Open", open, "Sec-Fetch-Site", "same-origin", "Origin", "https://host.example"); w.Code != 200 {
		t.Errorf("the page itself is refused: %d %s", w.Code, w.Body)
	}
}

func TestARequestHasALimit(t *testing.T) {
	h := host(t, Page{Surface: "s"})
	body := `{"surfaceId":"` + strings.Repeat("s", maxRequest) + `","hello":{"roleSetVersion":1}}`
	if w := post(h, "Open", body); !strings.Contains(w.Body.String(), "resource_exhausted") {
		t.Errorf("got %d %.200s", w.Code, w.Body)
	}
}

func get(h http.Handler, path string, header ...string) *http.Response {
	r := httptest.NewRequest("GET", "https://host.example"+path, nil)
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func TestThePageNamesItsSurfaceAndIsLockedDown(t *testing.T) {
	r := get(host(t, Page{Surface: `s"><script>`, Title: "<b>"}), "/status/")
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || !strings.Contains(string(b), `data-surface="s&#34;&gt;&lt;script&gt;"`) || !strings.Contains(string(b), "<title>&lt;b&gt;</title>") {
		t.Errorf("got %d %s", r.StatusCode, b)
	}
	if got := r.Header.Get("Content-Security-Policy"); got != policy {
		t.Errorf("Content-Security-Policy %q", got)
	}
	// Relative addresses only: the page works under any prefix.
	if strings.Contains(string(b), `src="/`) || strings.Contains(string(b), `href="/`) {
		t.Errorf("the page asks for an absolute path:\n%s", b)
	}
	b, _ = io.ReadAll(get(host(t, Page{Surface: "s"}), "/status/").Body)
	if !strings.Contains(string(b), "<title>s</title>") {
		t.Errorf("a page with no title has none:\n%s", b)
	}
}

func TestAnAssetIsSentOnceWhileItIsTheSame(t *testing.T) {
	h := host(t, Page{Surface: "s"})
	for path, kind := range map[string]string{"/status/app.js": "text/javascript", "/status/app.css": "text/css"} {
		r := get(h, path)
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 || len(b) == 0 || !strings.HasPrefix(r.Header.Get("Content-Type"), kind) {
			t.Fatalf("%s: %d, %d bytes, %q", path, r.StatusCode, len(b), r.Header.Get("Content-Type"))
		}
		if r := get(h, path, "If-None-Match", r.Header.Get("ETag")); r.StatusCode != http.StatusNotModified {
			t.Errorf("%s again: %d", path, r.StatusCode)
		}
	}
	for _, path := range []string{"/status/page/index.html", "/status/index.html", "/status/x"} {
		if r := get(h, path); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", path, r.StatusCode)
		}
	}
}
