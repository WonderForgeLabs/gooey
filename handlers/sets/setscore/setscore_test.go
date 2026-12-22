package setscore_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	sethandlers "github.com/WonderForgeLabs/gooey/handlers/sets"
	"github.com/WonderForgeLabs/gooey/handlers/sets/setscore"
)

type parityFile struct {
	Cases []struct {
		Name string `json:"name"`
		Fn   string `json:"fn"`
		Args []struct {
			Literal *string `json:"literal"`
			Bound   *string `json:"bound"`
			Text    *string `json:"text"`
		} `json:"args"`
		Want      *string `json:"want"`
		LoadError *string `json:"load_error"`
	} `json:"cases"`
}

func TestSetscoreNamesAreTheInventory(t *testing.T) {
	if !reflect.DeepEqual(setscore.Pack.Names, setscore.AllNames()) {
		t.Fatalf("Pack.Names = %v, AllNames() = %v", setscore.Pack.Names, setscore.AllNames())
	}
	if !reflect.DeepEqual(setscore.Pack.Names, sethandlers.AllNames()) {
		t.Fatalf("Pack.Names = %v, the native inventory = %v", setscore.Pack.Names, sethandlers.AllNames())
	}
}

func TestSetscoreEvalIsTotalAfterCheck(t *testing.T) {
	raw, err := os.ReadFile("../testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var f parityFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, c := range f.Cases {
		var args []pure.Arg
		var texts []string
		for _, a := range c.Args {
			if a.Literal != nil {
				args = append(args, pure.Arg{Literal: true, Text: *a.Literal})
				texts = append(texts, *a.Literal)
			} else {
				args = append(args, pure.Arg{Path: *a.Bound})
				texts = append(texts, *a.Text)
			}
		}
		cerr := setscore.Pack.Check(c.Fn, args)
		if c.LoadError != nil {
			if cerr == nil || !strings.Contains(cerr.Error(), *c.LoadError) {
				t.Errorf("%s: Check = %v, want an error containing %q", c.Name, cerr, *c.LoadError)
			}
			continue
		}
		if cerr != nil {
			t.Errorf("%s: Check = %v, want nil", c.Name, cerr)
			continue
		}
		got, err := setscore.Pack.Eval(c.Fn, texts)
		if err != nil {
			t.Errorf("%s: Eval after a passing Check failed: %v", c.Name, err)
			continue
		}
		if got != *c.Want {
			t.Errorf("%s: Eval = %q, want %q", c.Name, got, *c.Want)
		}
		ran++
	}
	if ran == 0 {
		t.Fatal("no parity case with a want ran")
	}
}
