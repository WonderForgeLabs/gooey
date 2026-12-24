//go:build wasip1

// Package wasihttp is an http.RoundTripper over wasi:http, for a pack's
// http.Client: Go's own transport opens sockets, which a pack has none of.
// The host decides every request by its origin
// (docs/specs/2026-12-24-gooey-pack-grants.md §4.3).
//
// It sends no body: no pack does yet, and a request with one is an error
// and not sent without it.
package wasihttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	witTypes "go.bytecodealliance.org/pkg/wit/types"

	clock "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/wasi_clocks_monotonic_clock"
	outgoing "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/wasi_http_outgoing_handler"
	types "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/wasi_http_types"
	poll "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/wasi_io_poll"
	streams "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/wasi_io_streams"
)

// Transport sends one request at a time, on a connection of its own.
type Transport struct{}

func (Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil && req.Body != http.NoBody {
		return nil, errors.New("wasihttp: a request with a body is not supported")
	}
	var head []witTypes.Tuple2[string, []uint8]
	for name, values := range req.Header {
		for _, v := range values {
			head = append(head, witTypes.Tuple2[string, []uint8]{F0: name, F1: []uint8(v)})
		}
	}
	if _, set := req.Header["User-Agent"]; !set {
		// As Go's own transport sends: some sites refuse a request with none.
		head = append(head, witTypes.Tuple2[string, []uint8]{F0: "User-Agent", F1: []uint8("Go-http-client/1.1")})
	}
	fields := types.FieldsFromList(head)
	if fields.IsErr() {
		return nil, errors.New("wasihttp: the host does not take these headers")
	}
	out := types.MakeOutgoingRequest(fields.Ok())
	scheme := types.MakeSchemeOther(req.URL.Scheme)
	switch req.URL.Scheme {
	case "http":
		scheme = types.MakeSchemeHttp()
	case "https":
		scheme = types.MakeSchemeHttps()
	}
	method := types.MakeMethodOther(req.Method)
	if req.Method == "" || req.Method == http.MethodGet {
		method = types.MakeMethodGet()
	}
	if out.SetMethod(method).IsErr() || out.SetScheme(witTypes.Some(scheme)).IsErr() ||
		out.SetAuthority(witTypes.Some(req.URL.Host)).IsErr() ||
		out.SetPathWithQuery(witTypes.Some(req.URL.RequestURI())).IsErr() {
		out.Drop()
		return nil, errors.New("wasihttp: the host does not take this URL")
	}

	sent := outgoing.Handle(out, witTypes.None[*types.RequestOptions]())
	if sent.IsErr() {
		return nil, failure(req, sent.Err())
	}
	future := sent.Ok()
	defer future.Drop()
	ready := future.Subscribe()
	err := wait(req.Context(), ready)
	ready.Drop()
	if err != nil {
		return nil, err
	}
	// None before it is ready, and an error once taken: neither here.
	got := future.Get().Some().Ok()
	if got.IsErr() {
		return nil, failure(req, got.Err())
	}
	return response(req, got.Ok())
}

func response(req *http.Request, in *types.IncomingResponse) (*http.Response, error) {
	status := int(in.Status())
	resp := &http.Response{
		Status:     strconv.Itoa(status) + " " + http.StatusText(status),
		StatusCode: status,
		Proto:      "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:        http.Header{},
		ContentLength: -1,
		Request:       req,
	}
	fields := in.Headers()
	for _, f := range fields.Entries() {
		resp.Header.Add(f.F0, string(f.F1))
	}
	fields.Drop()
	consumed := in.Consume()
	if consumed.IsErr() {
		in.Drop()
		return nil, errors.New("wasihttp: the response has no body to read")
	}
	b := &body{ctx: req.Context(), response: in, body: consumed.Ok()}
	stream := b.body.Stream()
	if stream.IsErr() {
		b.Close()
		return nil, errors.New("wasihttp: the response has no body to read")
	}
	b.stream = stream.Ok()
	resp.Body = b
	return resp, nil
}

// body reads a response's body and then lets its handles go, each before
// the one it came from.
type body struct {
	ctx      context.Context
	response *types.IncomingResponse
	body     *types.IncomingBody
	stream   *streams.InputStream
	closed   bool
}

func (b *body) Read(p []byte) (int, error) {
	if b.closed {
		return 0, http.ErrBodyReadAfterClose
	}
	if len(p) == 0 {
		return 0, nil
	}
	for {
		got := b.stream.Read(uint64(len(p)))
		if got.IsErr() {
			e := got.Err()
			if e.Tag() == streams.StreamError_Closed {
				return 0, io.EOF
			}
			failed := e.LastOperationFailed()
			defer failed.Drop()
			return 0, errors.New(failed.ToDebugString())
		}
		if data := got.Ok(); len(data) > 0 {
			return copy(p, data), nil
		}
		ready := b.stream.Subscribe()
		err := wait(b.ctx, ready)
		ready.Drop()
		if err != nil {
			return 0, err
		}
	}
}

func (b *body) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	if b.stream != nil {
		b.stream.Drop()
	}
	b.body.Drop()
	b.response.Drop()
	return nil
}

// wait waits for p, no longer than ctx's deadline. Nothing else in the
// pack runs meanwhile: a component has one thread.
func wait(ctx context.Context, p *poll.Pollable) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		p.Block()
		return nil
	}
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return context.DeadlineExceeded
		}
		// The host can end the wait early: outside an event call it lets no
		// pack sleep. So the timer says only to look at the time again.
		timer := clock.SubscribeDuration(uint64(left))
		ready := poll.Poll([]*poll.Pollable{p, timer})
		timer.Drop()
		if slices.Contains(ready, 0) {
			return nil
		}
	}
}

// failure is what the host's error means.
func failure(req *http.Request, e types.ErrorCode) error {
	host := req.URL.Host
	switch e.Tag() {
	case types.ErrorCode_HttpRequestDenied:
		return fmt.Errorf("this package is not allowed to reach %s://%s", req.URL.Scheme, host)
	case types.ErrorCode_DnsError, types.ErrorCode_DnsTimeout, types.ErrorCode_DestinationNotFound:
		return fmt.Errorf("no address was found for %s", host)
	case types.ErrorCode_DestinationUnavailable, types.ErrorCode_DestinationIpUnroutable:
		return fmt.Errorf("%s cannot be reached", host)
	case types.ErrorCode_ConnectionRefused:
		return fmt.Errorf("%s refused the connection", host)
	case types.ErrorCode_ConnectionTerminated, types.ErrorCode_HttpResponseIncomplete:
		return fmt.Errorf("%s closed the connection", host)
	case types.ErrorCode_ConnectionTimeout, types.ErrorCode_ConnectionReadTimeout, types.ErrorCode_HttpResponseTimeout:
		return fmt.Errorf("%s took too long", host)
	case types.ErrorCode_TlsCertificateError, types.ErrorCode_TlsProtocolError, types.ErrorCode_TlsAlertReceived:
		return fmt.Errorf("no secure connection to %s: its certificate or TLS was refused", host)
	case types.ErrorCode_HttpProtocolError:
		return fmt.Errorf("%s did not answer in HTTP", host)
	}
	return fmt.Errorf("the request to %s failed (wasi:http error %d)", host, e.Tag())
}
