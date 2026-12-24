// Package web serves gooey.serve.v1 to an ordinary browser over HTTP: the
// calls (RPC), and a page that opens one surface and draws it (Handler).
//
// The page is the browser client clients/web/gooey-react, built and
// committed under page/, so a host needs no Node and one binary holds
// everything. The app, its values and every action stay in the host's
// process; the browser holds the semantic tree and nothing else.
//
// Both are plain http.Handlers, so the host puts its own login check in
// front of them. This package adds no login of its own:
//
//	srv := grpc.NewServeServer(resolve, authorize)
//	page := web.Handler(srv, web.Page{Surface: "status", Title: "Status"})
//	mux.Handle("/status/", login(http.StripPrefix("/status", page)))
//
// The page asks for everything relative to its own address, so it works
// under any prefix that ends in a slash. The context of a call is the HTTP
// request's: a login check that stores who is asking with
// http.Request.WithContext is what the server's authorize reads.
//
// Decision record: docs/specs/2026-12-24-serve-web-client.md.
package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/grpc/status"

	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

// maxRequest is the largest request a browser may send, in bytes. An act
// is a node id and at most one field's text.
const maxRequest = 1 << 20

//go:embed page
var files embed.FS

var index = template.Must(template.ParseFS(files, "page/index.html"))

// RPC serves s's Open, Get and Act over HTTP POST, at the paths
// /gooey.serve.v1.ServeService/Open and so on, in the Connect protocol
// (and in gRPC-Web and gRPC, which connect-go answers on the same paths).
// A browser client such as @connectrpc/connect-web calls it.
//
// It refuses a request that a page of another origin sent
// (http.CrossOriginProtection), because the login in front of it is
// usually a cookie, which a browser sends whoever asks.
//
// s is any ServeService server, such as a *grpc.ServeServer. Its gRPC
// status errors keep their code and message.
func RPC(s servev1.ServeServiceServer) http.Handler {
	mux := http.NewServeMux()
	handle(mux, servev1.ServeService_Open_FullMethodName, s.Open)
	handle(mux, servev1.ServeService_Get_FullMethodName, s.Get)
	handle(mux, servev1.ServeService_Act_FullMethodName, s.Act)
	return http.NewCrossOriginProtection().Handler(mux)
}

func handle[Req, Res any](mux *http.ServeMux, procedure string, call func(context.Context, *Req) (*Res, error)) {
	mux.Handle(procedure, connect.NewUnaryHandler(procedure,
		func(ctx context.Context, req *connect.Request[Req]) (*connect.Response[Res], error) {
			res, err := call(ctx, req.Msg)
			if err != nil {
				return nil, connectError(err)
			}
			out := connect.NewResponse(res)
			// A tree is one person's: no cache may keep it.
			out.Header().Set("Cache-Control", "no-store")
			return out, nil
		}, connect.WithReadMaxBytes(maxRequest)))
}

// connectError carries a gRPC status error over: the codes are the same
// numbers in both. An error that is no status is the server's own fault,
// and its text stays here.
func connectError(err error) error {
	st, ok := status.FromError(err)
	if !ok {
		return connect.NewError(connect.CodeInternal, errors.New("the call failed"))
	}
	return connect.NewError(connect.Code(st.Code()), errors.New(st.Message()))
}

// Page is what Handler's page shows.
type Page struct {
	// Surface is the id of the surface the page opens.
	Surface string
	// Title is the browser tab's title. Empty is the surface's id.
	Title string
}

// policy is the page's Content-Security-Policy: its own script and style,
// calls to its own origin, and nothing else. Images may also be data: or
// blob: URLs, which a client that draws its own images makes.
const policy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; " +
	"img-src 'self' data: blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

// Handler serves the page that opens p.Surface on s, and s's calls (RPC),
// under one path: "/" is the page. Mount it under a prefix that ends in a
// slash, with http.StripPrefix.
//
// The page says which surface it opens, but it is not what stops a
// browser from asking for another: s's authorize is.
func Handler(s servev1.ServeServiceServer, p Page) http.Handler {
	if p.Title == "" {
		p.Title = p.Surface
	}
	mux := http.NewServeMux()
	mux.Handle("POST /gooey.serve.v1.ServeService/", RPC(s))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		headers(w, "text/html; charset=utf-8")
		index.Execute(w, p)
	})
	mux.Handle("GET /app.js", asset("page/app.js", "text/javascript; charset=utf-8"))
	mux.Handle("GET /app.css", asset("page/app.css", "text/css; charset=utf-8"))
	return mux
}

// asset serves one built file. A browser asks again each time and gets
// "not modified" while the file is the same, so a new build is never
// mixed with an old one.
func asset(name, contentType string) http.Handler {
	b, err := files.ReadFile(name)
	if err != nil {
		panic(err) // embedded: a build without it does not compile the page
	}
	sum := sha256.Sum256(b)
	etag := `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers(w, contentType)
		w.Header().Set("ETag", etag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	})
}

func headers(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
}
