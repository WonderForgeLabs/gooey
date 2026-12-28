package phone

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/serve"
)

// FilePage is the page of the .gooey file src, or a page that says why it
// has none. The file's <x:Property> declarations are its state, as they are
// for the runner (hosts/player/load). Everything else it may use is what a
// served page may, because package serve seals it the same.
func FilePage(src []byte) serve.Surface {
	s, err := filePage(src)
	if err != nil {
		return serve.Surface{ID: "file", Kind: serve.KindPage, Markup: refusal,
			Values: map[string]any{"Why": strings.ReplaceAll(err.Error(), "serve: ", "")}}
	}
	return s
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
	sess, err := serve.Open(s, serve.Hello{Client: "gooey-android", RoleSetVersion: serve.RoleSetVersion}, serve.Config{})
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
	var x string
	for prefix, uri := range ns {
		if uri == markup.XNamespace {
			x = prefix
		}
	}
	if x == "" {
		return src, nil
	}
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
		switch t := tok.(type) {
		case xml.StartElement:
			end := int(dec.InputOffset())
			if depth == 0 {
				out.Write(src[:start])
				declares := regexp.MustCompile(`\s+xmlns:` + regexp.QuoteMeta(x) + `\s*=\s*("[^"]*"|'[^']*')`)
				out.Write(declares.ReplaceAll(src[start:end], nil))
				kept = end
			}
			if depth == 1 && t.Name.Space == x && t.Name.Local == "Property" {
				out.Write(src[kept:start])
				inside = true
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 1 && inside {
				kept, inside = int(dec.InputOffset()), false
			}
		}
	}
}
