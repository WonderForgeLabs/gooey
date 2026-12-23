package markup

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

// TestADocumentHasExactlyOneRootAndItsSyntaxErrorsSayWhere pins #590.
// parse once broke out of its token loop on ANY decoder error and kept
// whichever top-level element closed last, so:
//
//   - two <Gooey> roots built the second one and said nothing;
//   - a syntax error after the root closed was ignored, and the file loaded;
//   - a syntax error inside the tree surfaced as "markup: no root element",
//     with no line, so nothing pointed the author at the bad byte.
//
// Every one of these is resolvable at load time, so each must fail there
// and say what is wrong.
func TestADocumentHasExactlyOneRootAndItsSyntaxErrorsSayWhere(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string // every fragment must appear in the error
	}{
		{
			name: "two roots",
			src:  "<Gooey><Text>first</Text></Gooey>\n<Gooey><Text>second</Text></Gooey>",
			want: []string{"second top-level element", "<Gooey>"},
		},
		{
			name: "garbage after the root",
			src:  "<Gooey><Text>a</Text></Gooey>\n<",
			want: []string{"line 2:"},
		},
		{
			name: "syntax error inside the tree",
			src:  "<Gooey>\n<VStack>\n<Text>a & b</Text>\n</VStack>\n</Gooey>",
			want: []string{"line 3:"},
		},
		{
			// encoding/xml does not check text outside the root: it comes
			// back as an ordinary CharData token, with no error.
			name: "text after the root",
			src:  "<Gooey><Text>a</Text></Gooey>\n\noops\n",
			want: []string{"line 3:", "text outside the root", "oops"},
		},
		{
			// XML whitespace is space, tab, CR and LF only (XML 1.0
			// section 2.3). A no-break space is content, so it is text
			// outside the root, on the line where it sits.
			name: "a no-break space after the root",
			src:  "<Gooey><Text>a</Text></Gooey>\n\u00a0\n",
			want: []string{"line 2:", "text outside the root"},
		},
		{
			// The error names the first content and its line: the
			// no-break space on line 2, not the word on line 3.
			name: "a no-break space before text after the root",
			src:  "<Gooey><Text>a</Text></Gooey>\n\u00a0\noops\n",
			want: []string{"line 2:", `"\u00a0"`},
		},
		{
			// A byte-order mark is forgiven only at byte 0. Anywhere
			// else it is content, whatever text comes before it.
			name: "a byte-order mark after a trailing comment",
			src:  "<Gooey><Text>a</Text></Gooey>\n<!-- tail -->\ufeff\n",
			want: []string{"line 2:", "text outside the root"},
		},
		{
			name: "a byte-order mark after a leading comment",
			src:  "<!-- head -->\ufeff\n<Gooey><Text>a</Text></Gooey>",
			want: []string{"line 1:", "text outside the root"},
		},
		{
			name: "text before the root",
			src:  "oops\n<Gooey><Text>a</Text></Gooey>",
			want: []string{"line 1:", "text outside the root", "oops"},
		},
		{
			// The line is where the second root's start tag BEGINS, not
			// the line of its closing '>' after a multi-line attribute list.
			name: "second root with a multi-line start tag",
			src:  "<Gooey><Text>a</Text></Gooey>\n<Gooey\n  Theme=\"x\"\n>\n</Gooey>",
			want: []string{"line 2:", "second top-level element"},
		},
		{
			name: "unclosed root",
			src:  "<Gooey>\n<Text>a</Text>\n",
			want: []string{"unexpected EOF"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Build([]byte(tc.src), &Context{Dispatcher: gooey.NewDispatcher()})
			if err == nil {
				t.Fatalf("%q built without error; want a load error naming %q", tc.src, tc.want)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
			if strings.Contains(err.Error(), "no root element") {
				t.Errorf("error %q blames a missing root; the document has one", err)
			}
		})
	}
}

// TestTrailingWhitespaceAndCommentsAfterTheRootStillLoad is the other side
// of #590's fix: only a second ELEMENT, text outside the root or a syntax
// error is refused. A byte-order mark, a newline, a comment or a
// processing instruction around <Gooey> is legal XML and common in
// hand-written files.
func TestTrailingWhitespaceAndCommentsAfterTheRootStillLoad(t *testing.T) {
	src := "<?xml version=\"1.0\"?>\n<!-- head -->\n<Gooey><Text>a</Text></Gooey>\n<!-- tail -->\n\n"
	if _, err := Build([]byte("\ufeff"+src), &Context{Dispatcher: gooey.NewDispatcher()}); err != nil {
		t.Fatalf("a document that starts with a byte-order mark failed to load: %v", err)
	}
	if _, err := Build([]byte(src), &Context{Dispatcher: gooey.NewDispatcher()}); err != nil {
		t.Fatalf("a document with a prolog, comments and trailing whitespace failed to load: %v", err)
	}
}
