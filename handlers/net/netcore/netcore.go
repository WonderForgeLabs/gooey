// Package netcore is the net namespace as functions over an *http.Client:
// the logic the native provider (handlers/net) and the WASM pack
// (hosts/packs/net) share. What may be reached is not decided here: the
// client's transport is the grant's extent.
package netcore

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// NameGet is the one function the namespace provides in v1.
const NameGet = "Get"

// Names lists every function, in AllNames' order.
func Names() []string { return []string{NameGet} }

const (
	// DefaultMaxBody is how much of a body Get gives unless the host sets
	// another cap.
	DefaultMaxBody = 1 << 20
	// Timeout is how long one Get may take, redirects and body included.
	Timeout = 30 * time.Second
)

// Check is the load-time checks of one call: the function and its arity.
func Check(fn string, args []pure.Arg) error {
	if fn != NameGet {
		return fmt.Errorf("unknown function %q; net provides: %s", fn, strings.Join(Names(), ", "))
	}
	if len(args) != 1 {
		return fmt.Errorf("Get takes 1 argument (the URL), got %d", len(args))
	}
	return nil
}

// Client fetches.
type Client struct {
	HTTP *http.Client
	// MaxBody is the most bytes of a body Get gives; the rest is cut.
	MaxBody int64
}

// Get is the body at a URL, or an "ERROR: …" text, the house v1
// convention: the string the target property will hold either way.
func (c Client) Get(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "ERROR: " + raw + ": " + err.Error()
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Sprintf("ERROR: %s: net:Get speaks http and https, not %q", raw, parsed.Scheme)
	}
	resp, err := c.HTTP.Get(raw)
	if err != nil {
		return "ERROR: " + err.Error()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, c.MaxBody))
	if err != nil {
		return fmt.Sprintf("ERROR: GET %s: %s", raw, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Sprintf("ERROR: GET %s: %s", raw, resp.Status)
	}
	return string(body)
}
