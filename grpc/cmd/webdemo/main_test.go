package main

import (
	"testing"

	"github.com/WonderForgeLabs/gooey/serve"
)

// Every page opens for a client on the current role set.
func TestPagesOpen(t *testing.T) {
	for id, values := range map[string]map[string]any{"board": board(), "order": order()} {
		markup, err := pages.ReadFile(id + ".gooey")
		if err != nil {
			t.Fatal(err)
		}
		s, err := serve.Open(serve.Surface{ID: id, Kind: serve.KindPage, Markup: markup, Values: values},
			serve.Hello{Client: "test", RoleSetVersion: serve.RoleSetVersion}, serve.Config{OnCommand: command})
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		s.Close()
	}
}
