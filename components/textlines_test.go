package components

import (
	"slices"
	"testing"
)

func TestTextLines(t *testing.T) {
	for in, want := range map[string][]string{
		"":                      {""},
		"a\nb":                  {"a", "b"},
		"a\r\nb\r\n":            {"a", "b", ""},
		"a\rb":                  {"a", "b"},
		"\tgo 1.27":             {"        go 1.27"},
		"ab\tc\td":              {"ab      c       d"},
		"\u4e16\tx":             {"\u4e16      x"},
		"a\x1b[31mb\x07\u009bc": {"a[31mbc"},
		"1234567\t8":            {"1234567 8"},
		"12345678\t9":           {"12345678        9"},
	} {
		if got := textLines(in); !slices.Equal(got, want) {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}
}
