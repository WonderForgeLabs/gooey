package browser

import (
	"context"
	"errors"
	"syscall/js"
)

// Get reads url with the page's own fetch, and returns the answer's status
// and body, whatever the status is. url may be relative to the page. The
// request is the page's: it carries the visitor's cookies to the page's own
// origin, and goes where the page's Content-Security-Policy lets it.
//
// A redirect is not followed, and its status is 0. A login in front of a
// host answers a signed-out visitor with one, to an origin whose answer
// this page could not read anyway.
//
// net/http works here too, and is the choice for more than a read. It about
// doubles what a visitor downloads (docs/specs/2026-12-25-serve-in-the-page.md).
func Get(ctx context.Context, url string) (status int, body []byte, err error) {
	abort := js.Global().Get("AbortController").New()
	stop := context.AfterFunc(ctx, func() { abort.Call("abort") })
	defer stop()
	res, err := await(js.Global().Call("fetch", url, map[string]any{
		"credentials": "same-origin", "redirect": "manual", "cache": "no-store", "signal": abort.Get("signal"),
	}))
	if err == nil {
		status = res.Get("status").Int()
		var buf js.Value
		if buf, err = await(res.Call("arrayBuffer")); err == nil {
			bytes := js.Global().Get("Uint8Array").New(buf)
			body = make([]byte, bytes.Length())
			js.CopyBytesToGo(body, bytes)
			return status, body, nil
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return 0, nil, err
}

// await waits for a promise. It must not run on the goroutine of a js.Func,
// which the page itself waits for.
func await(promise js.Value) (js.Value, error) {
	type settled struct {
		v   js.Value
		err error
	}
	done := make(chan settled, 1)
	then := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- settled{v: args[0]}
		return nil
	})
	defer then.Release()
	catch := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- settled{err: errors.New("browser: " + js.Global().Call("String", args[0]).String())}
		return nil
	})
	defer catch.Release()
	promise.Call("then", then, catch)
	s := <-done
	return s.v, s.err
}
