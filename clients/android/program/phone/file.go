package phone

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/handlers/pure/purenative"
	sethandlers "github.com/WonderForgeLabs/gooey/handlers/sets"
	strhandlers "github.com/WonderForgeLabs/gooey/handlers/str"
	"github.com/WonderForgeLabs/gooey/handlers/str/strcore"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/serve"
)

// FilePage is the page of the .gooey file src, or a page that says why it
// has none. The file's <x:Property> declarations are its state, as they are
// for the runner (hosts/player/load). Its elements are those of a served
// page, and FileConfig is what else it may use.
func FilePage(src []byte) serve.Surface {
	s, err := filePage(src)
	if err != nil {
		return serve.Surface{ID: "file", Kind: serve.KindPage, Markup: refusal,
			Values: map[string]any{"Why": strings.ReplaceAll(err.Error(), "serve: ", "")}}
	}
	return s
}

// maxText is the longest text that one call of str may make for a file, in
// cells or in bytes, so that no single line of it asks for all the memory. A
// file with thousands of long ones still can: then Android ends its page
// (Web.ended).
const maxText = 1 << 20

// text is str, held to maxText.
var text = pure.Pack{
	Names: strcore.Pack.Names,
	Check: func(fn string, args []pure.Arg) error {
		if err := strcore.Pack.Check(fn, args); err != nil {
			return err
		}
		if fn == strcore.NamePad {
			// Check has read it as a number already.
			if n, err := strconv.Atoi(strings.TrimSpace(args[1].Text)); err != nil || n > maxText {
				return fmt.Errorf("Pad width %s is more than %d", args[1].Text, maxText)
			}
		}
		return nil
	},
	Eval: func(fn string, args []string) (string, error) {
		size := 0
		switch fn {
		case strcore.NameReplace:
			size = strings.Count(args[0], args[1]) * len(args[2])
		case strcore.NameJoin:
			for _, a := range args[1:] {
				size += len(args[0]) + len(a)
			}
		}
		if size > maxText {
			return "", fmt.Errorf("the text would be longer than %d bytes", maxText)
		}
		return strcore.Pack.Eval(fn, args)
	},
}

// FileConfig grants a file the namespaces that only compute: a file is
// somebody else's, and these reach nothing on the phone or on a network.
func FileConfig() serve.Config {
	return serve.Config{Values: map[string]markup.ValueProvider{
		strhandlers.URI: purenative.Values(text),
		sethandlers.URI: sethandlers.New(),
	}}
}

var refusal = []byte(`<Gooey xmlns="wonderforge.io/gooey/2026"><VStack Gap="1">
  <Text Name="Refused" Style="fault">This file cannot run here.</Text>
  <Text Name="Why">{{.Why}}</Text>
</VStack></Gooey>`)

func filePage(src []byte) (serve.Surface, error) {
	decls, err := markup.Declarations(src)
	if err != nil {
		return serve.Surface{}, err
	}
	vals := make(map[string]any, len(decls))
	for _, d := range decls {
		if vals[d.Name], err = first(d); err != nil {
			return serve.Surface{}, err
		}
	}
	page, err := undeclared(src)
	if err != nil {
		return serve.Surface{}, err
	}
	s := serve.Surface{ID: "file", Kind: serve.KindPage, Version: 1, Markup: page, Values: vals}
	// What this finds, the page itself can only call "could not be opened".
	sess, err := serve.Open(s, serve.Hello{Client: "gooey-android", RoleSetVersion: serve.RoleSetVersion}, FileConfig())
	if err != nil {
		return serve.Surface{}, err
	}
	sess.Close()
	return s, nil
}

// first is the value d starts with.
func first(d markup.Declaration) (any, error) {
	h, err := d.AbsentValue()
	if err != nil {
		return nil, err
	}
	switch p := h.(type) {
	case *prop.Property[string]:
		return p.Get(), nil
	case *prop.Property[int]:
		return p.Get(), nil
	case *prop.Property[bool]:
		return p.Get(), nil
	case *prop.Property[float64]:
		return p.Get(), nil
	case *prop.Property[[]map[string]any]:
		return p.Get(), nil
	}
	return nil, fmt.Errorf("its property %s is of the type %s, which a page on the phone cannot hold", d.Name, d.Type)
}

// undeclared is src without its <x:Property> declarations and without the
// namespace that they are in, which served markup may not have: a served
// page's values come from its host, and here that is filePage.
func undeclared(src []byte) ([]byte, error) {
	ns, err := markup.Namespaces(src)
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(ns, func(_, uri string) bool { return uri != markup.XNamespace })
	if len(ns) == 0 {
		return src, nil
	}
	declares := regexp.MustCompile(`\s+xmlns:(` + strings.Join(slices.Sorted(maps.Keys(ns)), "|") + `)\s*=\s*("[^"]*"|'[^']*')`)
	var out bytes.Buffer
	dec := xml.NewDecoder(bytes.NewReader(src))
	depth, kept, inside := 0, 0, false
	for {
		start := int(dec.InputOffset())
		tok, err := dec.RawToken()
		if err == io.EOF {
			out.Write(src[kept:])
			return out.Bytes(), nil
		} else if err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 1 && ns[t.Name.Space] != "" && t.Name.Local == "Property" {
				out.Write(src[kept:start])
				inside = true
			}
			if !inside {
				out.Write(src[kept:start])
				out.Write(declares.ReplaceAll(src[start:end], nil))
				kept = end
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 1 && inside {
				kept, inside = end, false
			}
		}
	}
}
