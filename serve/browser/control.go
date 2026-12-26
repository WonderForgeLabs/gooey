package browser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/WonderForgeLabs/gooey/serve"
)

// The page's control over an open view: what gooey.control.v1 does to an
// app that runs, for a view that the page holds. The page asks through the
// object that open returned to it, so there is no address to reach and no
// global name to find: whoever the page does not pass it on to has nothing.
//
// It is no more than the page can do already, because the program, its
// values and its markup are in the page's hands. What it adds is that the
// markup is checked as Open checks it, and that the program runs on.

// controlRequest is one request: Method is a verb of gooey.control.v1, or
// GetMarkup, which that contract has no need of.
type controlRequest struct {
	Method string `json:"method"`
	// Name is the value that SetProperty sets, or the element that
	// PatchMarkup replaces.
	Name   string          `json:"name"`
	Value  json.RawMessage `json:"value"`
	Source string          `json:"source"`
}

type controlAnswer struct {
	Source string         `json:"source,omitempty"`
	Values map[string]any `json:"values,omitempty"`
	Error  string         `json:"error,omitempty"`
}

// control answers one request. It waits for the session, so it must not run
// on the page's own thread.
func (v *View) control(req []byte) []byte {
	out, err := v.answer(req)
	if err != nil {
		out = controlAnswer{Error: err.Error()}
	}
	if errors.Is(err, serve.ErrClosed) { // the session ended under it
		v.mu.Lock()
		if !v.ended {
			v.end(stopped)
		}
		v.mu.Unlock()
	}
	b, err := json.Marshal(out)
	if err != nil { // a NaN among the values
		b, _ = json.Marshal(controlAnswer{Error: err.Error()})
	}
	return b
}

func (v *View) answer(b []byte) (controlAnswer, error) {
	var in controlRequest
	if err := json.Unmarshal(b, &in); err != nil {
		return controlAnswer{}, fmt.Errorf("browser: a control request that is none: %w", err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.sess == nil || v.ended || v.ctx.Err() != nil {
		return controlAnswer{}, errors.New("browser: the page is not open")
	}
	switch in.Method {
	case "GetMarkup":
		return controlAnswer{Source: string(v.sess.Markup())}, nil
	case "ListValues":
		return controlAnswer{Values: v.sess.Values()}, nil
	case "SetProperty":
		held, ok := v.sess.Values()[in.Name]
		if !ok {
			return controlAnswer{}, fmt.Errorf("browser: the page has no value %q", in.Name)
		}
		x, err := likeHeld(in.Name, held, in.Value)
		if err != nil {
			return controlAnswer{}, err
		}
		if _, err := v.sess.SetValues(map[string]any{in.Name: x}); err != nil {
			return controlAnswer{}, err
		}
		v.show()
		return controlAnswer{}, nil
	case "ValidateMarkup":
		return controlAnswer{}, v.sess.ValidateMarkup([]byte(in.Source))
	case "SwapMarkup":
		_, err := v.sess.SwapMarkup([]byte(in.Source))
		return controlAnswer{}, v.reshaped(err)
	case "PatchMarkup":
		_, err := v.sess.PatchMarkup(in.Name, []byte(in.Source))
		return controlAnswer{}, v.reshaped(err)
	}
	return controlAnswer{}, fmt.Errorf("browser: there is no control method %q", in.Method)
}

// reshaped shows the page its new markup, which is a new version of the
// surface. The caller holds mu.
func (v *View) reshaped(err error) error {
	if err != nil {
		return err
	}
	v.surface.Version++
	clear(v.asked) // the requests of the old markup are dropped, and their IDs with them
	v.whole()
	return nil
}

// likeHeld reads a JSON value as the type that the surface holds for name.
func likeHeld(name string, held any, raw json.RawMessage) (any, error) {
	var x any
	if err := json.Unmarshal(raw, &x); err != nil {
		return nil, fmt.Errorf("browser: the value for %q is no JSON: %w", name, err)
	}
	whole := func() (float64, bool) {
		f, ok := x.(float64)
		return f, ok && f == math.Trunc(f) && math.Abs(f) <= 1<<53
	}
	want := ""
	switch held.(type) {
	case string:
		if s, ok := x.(string); ok {
			return s, nil
		}
		want = "a string"
	case bool:
		if b, ok := x.(bool); ok {
			return b, nil
		}
		want = "true or false"
	case int:
		if f, ok := whole(); ok {
			return int(f), nil
		}
		want = "a whole number"
	case int64:
		if f, ok := whole(); ok {
			return int64(f), nil
		}
		want = "a whole number"
	case float64:
		if f, ok := x.(float64); ok {
			return f, nil
		}
		want = "a number"
	default:
		return nil, fmt.Errorf("browser: %q is a list, which only the page's program sets", name)
	}
	return nil, fmt.Errorf("browser: the value of %q is %s, and this is %s", name, want, bytes.TrimSpace(raw))
}
