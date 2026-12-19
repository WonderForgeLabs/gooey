package components

import (
	"fmt"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/prop"
)

type denyAction struct{}

func (denyAction) Run()             {}
func (denyAction) CanExecute() bool { return false }

func TestSemanticsOfStockComponents(t *testing.T) {
	sel := prop.NewSource(1)
	check := prop.NewSource(true)
	cases := []struct {
		name string
		c    gooey.Component
		want gooey.Semantics
	}{
		{"VStack", &VStack{Gap: 2}, gooey.Semantics{Role: gooey.RoleStack,
			Hints: map[string]any{"axis": "vertical", "gap": 2}}},
		{"HStack", &HStack{Gap: 1}, gooey.Semantics{Role: gooey.RoleStack,
			Hints: map[string]any{"axis": "horizontal", "gap": 1}}},
		{"Grid", &Grid{Rows: []GridLen{{}, {}}, Cols: []GridLen{{}, {}, {}}}, gooey.Semantics{Role: gooey.RoleGrid,
			Hints: map[string]any{"rows": 2, "columns": 3}}},
		{"GridDefaultTrack", &Grid{}, gooey.Semantics{Role: gooey.RoleGrid,
			Hints: map[string]any{"rows": 1, "columns": 1}}},
		{"Border", &Border{Title: Str("Size")}, gooey.Semantics{Role: gooey.RoleGroup, Name: "Size",
			Hints: map[string]any{"title": "Size"}}},
		{"Tabs", &Tabs{Items: []TabItem{{Header: Str("a")}, {Header: Str("b")}}, Selected: sel}, gooey.Semantics{
			Role: gooey.RoleTabs, Value: 1}},
		{"TabsDisabled", &Tabs{Selected: sel, Changed: denyAction{}}, gooey.Semantics{
			Role: gooey.RoleTabs, Value: 1, States: gooey.States{Disabled: true}}},
		{"Text", &Text{Content: Str("hello")}, gooey.Semantics{Role: gooey.RoleText, Name: "hello"}},
		{"Button", &Button{Content: Str("Save")}, gooey.Semantics{Role: gooey.RoleButton, Name: "Save"}},
		{"ButtonDisabled", &Button{Content: Str("Save"), Click: denyAction{}}, gooey.Semantics{
			Role: gooey.RoleButton, Name: "Save", States: gooey.States{Disabled: true}}},
		{"Checkbox", &Checkbox{Label: Str("On"), Checked: check}, gooey.Semantics{Role: gooey.RoleCheck, Name: "On",
			Value: true, States: gooey.States{Checked: true}, Hints: map[string]any{"switch": false}}},
		{"Toggle", &Toggle{Label: Str("Wifi"), Checked: check, Changed: denyAction{}}, gooey.Semantics{
			Role: gooey.RoleCheck, Name: "Wifi", Value: true,
			States: gooey.States{Checked: true, Disabled: true}, Hints: map[string]any{"switch": true}}},
		{"Segmented", &Segmented{Options: Strs([]string{"S", "M", "L"}), Selected: sel}, gooey.Semantics{
			Role: gooey.RoleChoice, Value: 1, Hints: map[string]any{"options": []string{"S", "M", "L"}}}},
		{"TextBox", &TextBox{Text: Str("abc"), Error: Str("too short")}, gooey.Semantics{
			Role: gooey.RoleField, Value: "abc", States: gooey.States{Invalid: "too short"},
			Hints: map[string]any{"kind": "text"}}},
		{"Image", &Image{}, gooey.Semantics{Role: gooey.RoleImage}},
		{"ImageEmptyRef", &Image{Ref: Str("")}, gooey.Semantics{Role: gooey.RoleImage}},
		{"ImageRef", &Image{Ref: Str("photo.png")}, gooey.Semantics{Role: gooey.RoleImage,
			Value: map[string]any{"name": "photo.png", "mediaType": "image/png"}}},
		{"ImageUnknownExt", &Image{Ref: Str("photo.zzqq")}, gooey.Semantics{Role: gooey.RoleImage,
			Value: map[string]any{"name": "photo.zzqq", "mediaType": ""}}},
		{"ProgressBar", &ProgressBar{Value: prop.NewSource(40), Label: Str("Upload")}, gooey.Semantics{
			Role: gooey.RoleProgress, Name: "Upload", Value: 40,
			Hints: map[string]any{"determinate": true, "min": 0, "max": 100}}},
		{"ProgressBarIndeterminate", &ProgressBar{Indeterminate: prop.NewSource(true)}, gooey.Semantics{
			Role: gooey.RoleProgress, States: gooey.States{Busy: true},
			Hints: map[string]any{"determinate": false, "min": 0, "max": 100}}},
		{"Gauge", &Gauge{Value: prop.NewSource(70), Label: Str("CPU")}, gooey.Semantics{
			Role: gooey.RoleProgress, Name: "CPU", Value: 70,
			Hints: map[string]any{"determinate": true, "min": 0, "max": 100}}},
		{"Spinner", &Spinner{Label: Str("Loading")}, gooey.Semantics{
			Role: gooey.RoleProgress, Name: "Loading", States: gooey.States{Busy: true},
			Hints: map[string]any{"determinate": false}}},
		{"SpinnerPaused", &Spinner{Enabled: prop.NewSource(false)}, gooey.Semantics{
			Role: gooey.RoleProgress, Hints: map[string]any{"determinate": false}}},
		{"ItemsView", &ItemsView{Selected: sel}, gooey.Semantics{Role: gooey.RoleList, Value: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := gooey.SemanticsOf(tc.c)
			// %#v prints maps in key order and keeps types, so int 2 and "2" differ.
			if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", tc.want) {
				t.Fatalf("got  %+v\nwant %+v", got, tc.want)
			}
		})
	}
}
