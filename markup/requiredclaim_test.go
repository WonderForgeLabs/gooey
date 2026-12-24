package markup

import (
	"slices"
	"strings"
	"testing"
)

// undeclarable is every builtin that its own spec is not enough to build,
// because AttrSpec has no way to state what it needs. The value is the
// attribute that has to be added. An entry must stay true both ways: the
// element does not build without it, and does build with it.
var undeclarable = map[string]string{
	// Name is a universal attribute, so no element can declare it
	// Required, and <Companion> alone refuses to build without one.
	"Companion": `Name="probe"`,
	// Src or Ref: one arm of a choice.
	"Image": `Src="{{.Img}}"`,
	// Text or Separator="true": one arm of a choice.
	"MenuItem": `Text="Open"`,
}

// withUndeclarable adds what def needs beyond its spec to a probe that
// does not already have it.
func withUndeclarable(def *ElementDef, el string) string {
	extra := undeclarable[def.Name]
	if extra == "" || strings.Contains(el, extra) {
		return el
	}
	return strings.Replace(el, "<"+def.Name, "<"+def.Name+" "+extra, 1)
}

// TestEveryBuiltinBuildsFromItsOwnRequiredAttributes checks the claim
// AttrSpec.Required makes, in both directions (#489): an element written
// with only its Required attributes and slots loads, and it stops loading
// when any one of them is left out. A palette and a property grid read Required to
// decide what a new element must carry.
//
// The sweeps' probe cannot answer this. It adds a Name to every element
// and fills in probePrereqs, and both hide a requirement that the spec
// does not state. So this takes the bare probe and removes the Name.
func TestEveryBuiltinBuildsFromItsOwnRequiredAttributes(t *testing.T) {
	build := func(el string) error {
		_, err := Build([]byte("<Gooey>"+harnessFor("", el)+"</Gooey>"), defaultsContext())
		return err
	}
	// without is the element with every Required attribute but omit.
	without := func(def *ElementDef, omit string) string {
		return strings.Replace(probeElementBare(t, def, omit, ""), ` Name="probe"`, "", 1)
	}

	required := 0
	for _, def := range definedElements() {
		if !def.Known {
			continue // the spec says that its attribute list is not complete
		}
		el := without(def, "")
		err := build(el)
		extra, exempt := undeclarable[def.Name]
		// The omissions below need the extra too: without it they fail for
		// that reason, whatever they omit.
		with := func(el string) string { return withUndeclarable(def, el) }
		switch {
		case exempt && err == nil:
			t.Errorf("<%s> builds from its spec alone now; delete its undeclarable entry", def.Name)
		case exempt:
			if err := build(with(el)); err != nil {
				t.Errorf("undeclarable says <%s> needs only %s more, and it still does not build: %v",
					def.Name, extra, err)
				continue
			}
		case err != nil:
			t.Errorf("<%s> does not build from the attributes its spec marks Required, "+
				"so a palette offers markup that does not load. Mark what the loader "+
				"demands as Required: %v\n%s", def.Name, err, el)
			continue
		}
		for _, a := range def.Attrs {
			if !a.Required {
				continue
			}
			required++
			if build(with(without(def, a.Name))) == nil {
				t.Errorf("<%s %s> is marked Required, and the element loads without it",
					def.Name, a.Name)
			}
		}
		for i, slot := range def.Slots {
			if !slot.Required {
				continue
			}
			required++
			// A copy that does not mark the slot, so the probe leaves it out.
			unmarked := *def
			unmarked.Slots = slices.Clone(def.Slots)
			unmarked.Slots[i].Required = false
			if build(with(without(&unmarked, ""))) == nil {
				t.Errorf("<%s.%s> is marked Required, and the element loads without it",
					def.Name, slot.Name)
			}
		}
	}
	if required == 0 {
		t.Fatal("no builtin declares anything Required, so half of this test checked nothing")
	}
	for name := range undeclarable {
		switch def := elementDefs[name]; {
		case def == nil:
			t.Errorf("undeclarable names <%s>, which is not a builtin", name)
		case !def.Known:
			t.Errorf("undeclarable names <%s>, whose spec is not Known, so nothing above checks the entry", name)
		}
	}
}
