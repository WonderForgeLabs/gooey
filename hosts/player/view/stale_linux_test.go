//go:build linux

package view

import (
	"os"
	"strings"
	"testing"
)

// shownIn is the text of the rows of m's screen.
func shownIn(m Message) []string {
	var rows []string
	for _, spans := range m.Screen.Rows {
		var b strings.Builder
		for _, s := range spans {
			b.WriteString(s.T)
		}
		rows = append(rows, b.String())
	}
	return rows
}

// An edit that does not load leaves the page up and in use, and says why
// under it. The next one that loads takes that away.
func TestAnEditThatDoesNotLoadSaysWhy(t *testing.T) {
	const good = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="A" Type="string"/>
  <x:Property Name="B" Type="string"/>
  <VStack><TextBox Text="{{.A}}" Width="12"/><TextBox Text="{{.B}}" Width="12"/><Text>%</Text></VStack>
</Gooey>`
	r, file := startEditable(t, strings.Replace(good, "%", "first", 1), "")
	edit := func(src string) {
		t.Helper()
		// As an editor saves: never half of it.
		if err := os.WriteFile(file+".new", []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file+".new", file); err != nil {
			t.Fatal(err)
		}
	}
	shows := func(what string, has []string, not ...string) Message {
		t.Helper()
		return r.until(t, what, func(m Message) bool {
			all := strings.Join(shownIn(m), "\n")
			for _, s := range has {
				if !strings.Contains(all, s) {
					return false
				}
			}
			for _, s := range not {
				if strings.Contains(all, s) {
					return false
				}
			}
			return true
		})
	}
	const says = "This edit does not load"
	shows("the page is up", []string{"first"}, says)
	r.send(`{"keys":{"gestures":["tab"]}}`, `{"keys":{"text":"on"}}`)
	shows("the second field has text", []string{"on"})

	edit(strings.Replace(good, "<Text>%</Text>", `<Txet>one</Txet>`, 1))
	m := shows("it says why", []string{"first", says, "Txet"})
	if last := m.Screen.Rows[m.Rows-1]; len(last) == 0 {
		t.Error("the reason is not at the foot of the page")
	}
	// The focus is where it was, and the page works.
	r.send(`{"keys":{"text":"e"}}`)
	shows("the page takes text", []string{"one", says})

	edit(strings.Replace(good, "<Text>%</Text>", `<Etxt>two</Etxt>`, 1))
	shows("it says why the next one does not", []string{"first", says, "Etxt"}, "Txet")

	edit(strings.Replace(good, "%", "second", 1))
	shows("the edit that loads is up", []string{"second", "one"}, "first", says)
}
