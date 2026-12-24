package main

import (
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey/serve"
)

// Every page opens for a client on the current role set.
func TestPagesOpen(t *testing.T) {
	for id, values := range map[string]map[string]any{"board": board(time.Now(), time.Second), "order": order()} {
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
		// A board's later readings fit the page it was opened with.
		if id == "board" {
			if _, err := s.SetValues(board(time.Now().Add(5*time.Second), time.Second)); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		}
		s.Close()
	}
}
