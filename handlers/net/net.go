// Package nethandlers is the first handler namespace: HTTP from markup,
// with no app code.
//
//	<Gooey xmlns:net="gooey.dev/handlers/net">
//	  <Button Content="fetch" Click="{{net:Get .Url | into .Body}}"/>
//
// The host app grants the capability by registering the provider:
//
//	markup.RegisterHandlers(nethandlers.URI, nethandlers.New())
//
// Without that line the same markup fails to load, naming the URI it
// wanted — which is the whole point of registration-as-capability.
//
// v1 shape: one function (Get), body delivered as a string, failures
// delivered to the same target as an "ERROR: …" string. A page can
// therefore show what went wrong without a second binding; a status/err
// split is a later revision of the pipeline grammar, not of this
// provider.
package nethandlers

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/handlers/net/netcore"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/markup"
)

// URI is the namespace URI markup declares to reach this provider.
const URI = "gooey.dev/handlers/net"

// NameGet is the one function the namespace provides in v1.
const NameGet = netcore.NameGet

// AllNames lists every function the provider resolves — the pack's
// invocable inventory as data, per
// docs/specs/2026-08-10-pack-distribution.md.
func AllNames() []string { return netcore.Names() }

// DefaultMaxBody caps what a response can put into a property. A
// terminal shows a screenful; a runaway body should not become the
// application's memory profile.
const DefaultMaxBody = netcore.DefaultMaxBody

// Provider implements markup.HandlerProvider for the net namespace.
type Provider struct {
	client  *http.Client
	maxBody int64
}

// Option configures a Provider.
type Option func(*Provider)

// WithClient supplies the http.Client used for requests — the seam for
// tests, proxies, and auth-carrying transports. The app decides what
// the capability actually reaches; markup only names a URL.
func WithClient(c *http.Client) Option { return func(p *Provider) { p.client = c } }

// WithMaxBody caps the bytes read from a response.
func WithMaxBody(n int64) Option { return func(p *Provider) { p.maxBody = n } }

// New builds the provider. Register it to grant the namespace.
func New(opts ...Option) *Provider {
	p := &Provider{
		client:  &http.Client{Timeout: netcore.Timeout},
		maxBody: DefaultMaxBody,
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

// NewCommand resolves one {{net:…}} expression at load time.
func (p *Provider) NewCommand(c *markup.Call) (gooey.Command, error) {
	switch c.Fn {
	case NameGet:
		return p.get(c)
	}
	return nil, fmt.Errorf("unknown function %q; net provides: %s", c.Fn, strings.Join(AllNames(), ", "))
}

func (p *Provider) get(c *markup.Call) (gooey.Command, error) {
	args := make([]pure.Arg, len(c.Args))
	for i, a := range c.Args {
		if a.IsLiteral() {
			args[i] = pure.Arg{Literal: true, Text: a.String()}
		} else {
			args[i] = pure.Arg{Path: a.Path}
		}
	}
	if err := netcore.Check(c.Fn, args); err != nil {
		return nil, err
	}
	if !c.Target.Valid() {
		return nil, fmt.Errorf("Get needs a result target — add `| into .SomeProperty`")
	}
	client := netcore.Client{HTTP: p.client, MaxBody: p.maxBody}
	src, target := c.Args[0], c.Target
	return func() {
		// Read the argument handle HERE: the command runs on the UI
		// goroutine, where touching properties is legal. The value, not
		// the handle, is what crosses to the request goroutine.
		u, target := src.String(), target.ForCall()
		go func() { target.Deliver(client.Get(u)) }()
	}, nil
}
