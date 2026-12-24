// Command gooey-registry serves a directory of Gooey pack layouts over
// the read-only OCI distribution API (registry.Handler,
// docs/specs/2026-12-22-gooey-pack-registry.md "The server (Go)"):
//
//	gooey-registry [-addr ADDR] ROOT
//
// ROOT holds one OCI image layout per name, as
// `oras push --oci-layout ROOT/<name>:<tag> pack.wasm:application/vnd.gooey.pack.v1+wasm`
// writes it. ADDR defaults to 127.0.0.1:5000. A usage error, or a ROOT
// that is not a directory, exits 2. It runs until SIGINT or SIGTERM.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/WonderForgeLabs/gooey/hosts/registry"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:5000", "the address to listen on")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: gooey-registry [-addr ADDR] ROOT")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	// A root that is not a directory is a mistake in the command line,
	// told once here rather than as a 500 on every request.
	if fi, err := os.Stat(flag.Arg(0)); err != nil {
		fmt.Fprintf(os.Stderr, "gooey-registry: ROOT %s: %v\n", flag.Arg(0), err)
		os.Exit(2)
	} else if !fi.IsDir() {
		fmt.Fprintf(os.Stderr, "gooey-registry: ROOT %s is not a directory\n", flag.Arg(0))
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, *addr, flag.Arg(0), os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "gooey-registry:", err)
		os.Exit(1)
	}
}

// serve listens on addr, writes the line Task 5's cross-check script
// reads (`gooey-registry: serving <root> on http://<addr>/v2/`), and
// serves registry.Handler(root) until ctx ends; then it returns nil.
// Its server gives a request 10 s to send its headers and 30 s to send
// all of it, and closes a connection idle for 60 s; the handler sets
// each response's write
// deadline, scaled to a blob's size (registry.Handler).
// The handler is the server's whole handler: it answers every path
// that is not under /v2/ with 404 itself, and an http.ServeMux in front
// of it would redirect a name holding ".." to its cleaned form instead
// of letting the handler refuse it.
func serve(ctx context.Context, addr, root string, stderr io.Writer) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := newServer(root)
	fmt.Fprintf(stderr, "gooey-registry: serving %s on http://%s/v2/\n", root, ln.Addr())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		srv.Close()
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// newServer has no WriteTimeout: one deadline for every response would
// cut a large blob to a slow client, so registry.Handler sets each
// response's own, scaled to the blob's size. Its ReadTimeout bounds a
// client that stalls while it sends a request: the handler answers GET
// and HEAD and reads no body, and the ReadTimeout does not cut a
// response still being read (TestAReadTimeoutDoesNotCutASlowBlobRead).
func newServer(root string) *http.Server {
	return &http.Server{
		Handler:           registry.Handler(root),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}
