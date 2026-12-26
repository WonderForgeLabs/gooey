package main

import (
	"fmt"
	"maps"
	"strings"

	"github.com/WonderForgeLabs/gooey/markup"
)

// DECLARING A HANDLER NAMESPACE FROM THE PROPERTIES PANE (#500).
//
// A handler expression, {{t:Fire}}, needs a declaration of its prefix,
// xmlns:t="…", and no element declares an xmlns attribute, so no row of
// AttrsFor can hold one. The document root gets one row for all of its
// declarations instead.
//
// ON THE ROOT because a prefix is document-wide wherever it is declared
// (markup.parse keeps one table), and the root is where an open puts the
// envelope's declarations: see carryDeclarations.
//
// ONE ROW, NOT ONE FOR EACH PREFIX, because the pane has no gesture that
// adds a row, and because an open editor belongs to a row index: a row
// that left the list when its box was cleared would move the editor onto
// the next one.
//
// THE AUTHOR TYPES THE PREFIX. The description names the URIs that this
// process grants, and nothing is declared from that list: which prefix a
// document uses is the author's choice.

// NamespaceRowName is how that row is labelled. It is the part every
// declaration's spelling starts with, and it is not an attribute name, so
// nobody can copy it into markup as one.
const NamespaceRowName = "xmlns:"

// namespaceRow is the inspector row for n's declarations.
func (ed *editor) namespaceRow(n *node) attrRow {
	var decls []string
	held := namespaceAttrs(n)
	for _, k := range sortedKeys(held) {
		decls = append(decls, strings.TrimPrefix(k, "xmlns:")+"="+held[k])
	}
	// Two lines, because the description is two rows high and clips.
	doc := "prefix=URI, space between"
	if granted := markup.RegisteredHandlers(); len(granted) > 0 && ed.remote == nil {
		doc += "\ngranted: " + strings.Join(granted, " ")
	}
	return attrRow{
		name: NamespaceRowName,
		// Free text, so the per-Kind table gives it the caret.
		kind:  string(markup.KindString),
		legal: "prefix=URI",
		value: strings.Join(decls, " "),
		doc:   doc,
		cat:   markup.CategoryDesign,
		ns:    true,
	}
}

// parseNamespaces reads the row's text, prefix=URI pairs separated by
// spaces, into the attributes they stand for. A URI holds no space, and
// may hold "=", so each pair splits at its first one.
func parseNamespaces(text string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range strings.Fields(text) {
		prefix, uri, _ := strings.Cut(pair, "=")
		if uri == "" {
			return nil, fmt.Errorf("%q is not prefix=URI", pair)
		}
		// A prefix that no expression can use is of no use here, and it
		// is written into the document as part of an attribute NAME,
		// which nothing escapes.
		if p, ok := handlerPrefix("{{" + prefix + ":F}}"); !ok || p != prefix {
			return nil, fmt.Errorf("%q cannot be a namespace prefix", prefix)
		}
		k := "xmlns:" + prefix
		if _, twice := out[k]; twice {
			return nil, fmt.Errorf("prefix %q is declared twice", prefix)
		}
		out[k] = uri
	}
	return out, nil
}

// declareNamespaces makes text the whole set of n's prefixed
// declarations. On an error n is as it was. opened is what the row held
// when its editor opened.
//
// A DECLARATION FURTHER DOWN REPLACES THIS ONE, because markup.parse keeps
// one table and writes each into it as it reads. So a prefix that is bound to another URI below n
// is refused: the row would show a declaration that does nothing. One
// that the row held already stays, since the file said so.
func declareNamespaces(n *node, text, opened string) error {
	decls, err := parseNamespaces(text)
	if err != nil {
		return err
	}
	was, _ := parseNamespaces(opened)
	below := map[string]string{}
	inner := *n
	inner.Attrs = nil
	collectNamespaces(&inner, below)
	for _, k := range sortedKeys(decls) {
		if uri, ok := below[k]; ok && uri != decls[k] && was[k] != decls[k] {
			return fmt.Errorf("an element inside it declares %s=%q, and that one is used", k, uri)
		}
	}
	setNamespaces(n, decls)
	return nil
}

// namespaceAttrs is a copy of n's prefixed declarations.
func namespaceAttrs(n *node) map[string]string {
	out := map[string]string{}
	for k, v := range n.Attrs {
		if isNamespaceAttr(k) {
			out[k] = v
		}
	}
	return out
}

// setNamespaces makes decls the whole set of n's prefixed declarations.
func setNamespaces(n *node, decls map[string]string) {
	maps.DeleteFunc(n.Attrs, func(k, _ string) bool { return isNamespaceAttr(k) })
	maps.Copy(n.Attrs, decls)
}
