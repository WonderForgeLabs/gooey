package browser

import (
	"fmt"
	"os"
	"syscall/js"
)

// Serve gives the page the program's surfaces, and does not return: the
// program runs until the page is gone. It is all that a main does after it
// has set itself up.
//
// The page starts the program with one argument, the name of the global
// function that takes what Serve offers (clients/web/gooey-react,
// src/wasm.ts). A program started any other way ends here, and says so.
func Serve(open Open) {
	var ready js.Value
	if len(os.Args) == 2 {
		ready = js.Global().Get(os.Args[1])
	}
	if ready.Type() != js.TypeFunction {
		fmt.Fprintln(os.Stderr, "gooey: this program serves a page of its own: load it with wasmTransport of gooey-react")
		os.Exit(2)
	}
	// open(surface, hello, message) starts a view and returns its act(json),
	// again(), which asks for the whole tree, control(json, answer), whose
	// answer is called once, later, and close(). hello and the two requests
	// are JSON, and so is what message and answer get.
	ready.Invoke(js.FuncOf(func(_ js.Value, args []js.Value) any {
		hello, err := decodeHello([]byte(args[1].String()))
		if err != nil {
			return refusal(err)
		}
		message := args[2]
		v := newView(open, args[0].String(), hello, func(b []byte) { message.Invoke(string(b)) })

		var act, again, control, end js.Func
		act = js.FuncOf(func(_ js.Value, args []js.Value) any {
			a, err := DecodeAct([]byte(args[0].String()))
			if err != nil {
				return refusal(err)
			}
			v.act(a)
			return nil
		})
		again = js.FuncOf(func(js.Value, []js.Value) any {
			v.again()
			return nil
		})
		control = js.FuncOf(func(_ js.Value, args []js.Value) any {
			req, answer := []byte(args[0].String()), args[1]
			go func() { answer.Invoke(string(v.control(req))) }()
			return nil
		})
		end = js.FuncOf(func(js.Value, []js.Value) any {
			v.close()
			act.Release()
			again.Release()
			control.Release()
			end.Release()
			return nil
		})
		return map[string]any{"act": act, "again": again, "control": control, "close": end}
	}))
	select {}
}

// refusal is what the page gets for a message this program cannot read,
// which means that the two were built from different contracts.
func refusal(err error) any { return map[string]any{"error": err.Error()} }
