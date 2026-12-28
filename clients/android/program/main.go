//go:build js

// Command program is the engine of the Gooey app for Android: gooey itself,
// in the app's web view. It serves the app's home page, and the page of each
// .gooey file that the person opens. clients/android/README.md has the rest.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"syscall/js"

	"github.com/WonderForgeLabs/gooey/clients/android/program/phone"
	"github.com/WonderForgeLabs/gooey/serve"
	"github.com/WonderForgeLabs/gooey/serve/browser"
)

func main() { browser.Serve(open) }

func open(ctx context.Context, v *browser.View) (serve.Surface, serve.Config, error) {
	if id, ok := strings.CutPrefix(v.Surface, "file:"); ok {
		status, src, err := browser.Get(ctx, "/files/"+id)
		if err != nil {
			return serve.Surface{}, serve.Config{}, err
		}
		if status != 200 {
			return serve.Surface{}, serve.Config{}, fmt.Errorf("the file answered %d", status)
		}
		return phone.FilePage(src), phone.FileConfig(), nil
	}
	if v.Surface != "home" {
		return serve.Surface{}, serve.Config{}, fmt.Errorf("there is no page %q", v.Surface)
	}
	h, err := phone.NewHome(app{js.Global().Get("gooeyApp")}, v.SetValues)
	if err != nil {
		return serve.Surface{}, serve.Config{}, err
	}
	// The app calls it when it has a file more.
	changed := js.FuncOf(func(js.Value, []js.Value) any {
		go func() {
			if err := h.Refresh(); err != nil {
				fmt.Fprintln(os.Stderr, "gooey: the files cannot be shown:", err)
			}
		}()
		return nil
	})
	js.Global().Set("gooeyFilesChanged", changed)
	context.AfterFunc(ctx, func() {
		// A page that opened since then has put its own there.
		if js.Global().Get("gooeyFilesChanged").Equal(changed.Value) {
			js.Global().Delete("gooeyFilesChanged")
		}
		changed.Release()
	})
	s, cfg := h.Surface()
	return s, cfg, nil
}

// app is the object that clients/web/gooey-react/android/main.tsx makes of
// what HomeActivity gives the page.
type app struct{ js.Value }

func (a app) Servers() string                 { return a.Call("servers").String() }
func (a app) SaveServers(s string)            { a.Call("saveServers", s) }
func (a app) RemoveFile(id string)            { a.Call("removeFile", id) }
func (a app) PickFile()                       { a.Call("pickFile") }
func (a app) OpenFile(id string)              { a.Call("openFile", id) }
func (a app) OpenServer(address, name string) { a.Call("openServer", address, name) }

func (a app) Files() []phone.File {
	var fs []phone.File
	if err := json.Unmarshal([]byte(a.Call("files").String()), &fs); err != nil {
		fmt.Fprintln(os.Stderr, "gooey: the list of files cannot be read:", err)
	}
	return fs
}
