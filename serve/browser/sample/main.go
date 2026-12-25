//go:build js

// Command sample is a page that runs in the browser with nothing behind it:
// a tally, a name to type, a clock that the program moves by itself, and a
// file beside the page to read.
// clients/web/gooey-react builds it for its tests, and its README says how
// to look at it.
package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey/serve"
	"github.com/WonderForgeLabs/gooey/serve/browser"
)

const page = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:serve="wonderforge.io/gooey/serve">
  <VStack Gap="1">
    <Text Name="Title">Runs in this page</Text>
    <Text Name="Up" Style="muted">{{.Up}}</Text>
    <Text>Your name</Text>
    <TextBox Name="Who" Text="{{.Who}}"/>
    <HStack Gap="1">
      <Button Name="Add" Content="Add one" Click="{{serve:Command ` + "`add` .Who" + `}}"/>
      <Button Name="Read" Content="Read the note" Click="{{serve:Command ` + "`read`" + `}}"/>
      <Button Name="Crash" Content="Crash the program" Click="{{serve:Command ` + "`crash`" + `}}"/>
    </HStack>
    <Text Name="Tally">{{.Tally}}</Text>
    <Text Name="Note">{{.Note}}</Text>
  </VStack>
</Gooey>`

func main() { browser.Serve(open) }

func open(ctx context.Context, v *browser.View) (serve.Surface, serve.Config, error) {
	if v.Surface != "sample" {
		return serve.Surface{}, serve.Config{}, errors.New("there is only the surface sample")
	}
	go func() {
		start, tick := time.Now(), time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				v.SetValues(map[string]any{"Up": fmt.Sprintf("Open for %d s", int(now.Sub(start).Seconds()+0.5))})
			}
		}
	}()
	n := 0 // commands of a view run one at a time
	command := func(_, name string, args []string) error {
		switch name {
		case "crash":
			panic("the button asked for it")
		case "read":
			if err := v.SetValues(map[string]any{"Note": "Reading…"}); err != nil {
				return err
			}
			status, body, err := browser.Get(ctx, "note.txt")
			note := strings.TrimSpace(string(body))
			if err != nil {
				note = "It cannot be read: " + err.Error()
			} else if status != 200 {
				note = fmt.Sprintf("There is no note: %d", status)
			}
			return v.SetValues(map[string]any{"Note": note})
		}
		n++
		who := args[0]
		if who == "" {
			who = "nobody"
		}
		return v.SetValues(map[string]any{"Tally": fmt.Sprintf("%d from %s", n, who)})
	}
	return serve.Surface{
		Kind: serve.KindPage, Version: 1, Markup: []byte(page),
		Values: map[string]any{"Up": "Just opened", "Who": "", "Tally": "Nothing yet", "Note": ""},
	}, serve.Config{OnCommand: command}, nil
}
