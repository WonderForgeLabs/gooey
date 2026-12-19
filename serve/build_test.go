package serve

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// buildTree builds body with ctx and walks it, naming components from
// ctx.Named.
func buildTree(t *testing.T, body string, ctx *markup.Context) (*Node, gooey.Component) {
	t.Helper()
	root, err := markup.Build(page(body), ctx)
	if err != nil {
		t.Fatal(err)
	}
	return Tree(root, namesOf(ctx)), root
}

func namesOf(ctx *markup.Context) map[gooey.Component]string {
	names := map[gooey.Component]string{}
	for n, c := range ctx.Named {
		names[c] = n
	}
	return names
}

// dump is the canonical JSON form of a tree: encoding/json sorts map
// keys, so two equal trees dump to equal strings.
func dump(t *testing.T, n *Node) string {
	t.Helper()
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ids lists every node id in pre-order.
func ids(n *Node) []string {
	out := []string{n.ID}
	for _, c := range n.Children {
		out = append(out, ids(c)...)
	}
	return out
}

func find(n *Node, id string) *Node {
	if n.ID == id {
		return n
	}
	for _, c := range n.Children {
		if f := find(c, id); f != nil {
			return f
		}
	}
	return nil
}

func mustFind(t *testing.T, n *Node, id string) *Node {
	t.Helper()
	f := find(n, id)
	if f == nil {
		t.Fatalf("no node %q in %v", id, ids(n))
	}
	return f
}

const everyRoleDoc = `<VStack>
  <Text Name="title">Hello</Text>
  <Grid Rows="1*,1*" Cols="1*,1*"><Text Grid.Row="1" Grid.Col="1" Grid.ColSpan="1">A</Text><Button Content="Go" Click="{{.Go}}"/></Grid>
  <Tabs Selected="{{.Selected}}"><Tab Header="One"><Text>a</Text></Tab><Tab Header="Two"><Text>b</Text></Tab></Tabs>
  <TextBox Text="{{.Text}}"><Validate Required="true" MinLen="2" MaxLen="8" Pattern="^[a-z]+$"/></TextBox>
  <ItemsView Items="{{.Items}}"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>
  <Image Ref="{{.Blob}}" Cols="4" Rows="2"/>
</VStack>`

func everyRoleContext() *markup.Context {
	ctx := testContext()
	ctx.Values["Go"] = gooey.Command(func() {})
	return ctx
}

func TestTreeIdsAreDeterministic(t *testing.T) {
	a, _ := buildTree(t, everyRoleDoc, everyRoleContext())
	b, _ := buildTree(t, everyRoleDoc, everyRoleContext())
	if da, db := dump(t, a), dump(t, b); da != db {
		t.Fatalf("two builds of one document differ:\n%s\n%s", da, db)
	}
	want := []string{
		"r", "r/title",
		"r/1", "r/1/0", "r/1/1",
		"r/2", "r/2/0", "r/2/0/0", "r/2/1", "r/2/1/0",
		"r/3",
		"r/4", "r/4/i:0", "r/4/i:0/0", "r/4/i:1", "r/4/i:1/0",
		"r/5",
	}
	if got := ids(a); !slices.Equal(got, want) {
		t.Fatalf("ids = %v\nwant %v", got, want)
	}
}

func TestNamedElementIdUsesName(t *testing.T) {
	n, _ := buildTree(t, `<VStack><Text Name="title">a</Text><Text>b</Text><HStack Name="bar"><Text Name="x">c</Text><Text>d</Text></HStack></VStack>`, testContext())
	if got, want := ids(n), []string{"r", "r/title", "r/1", "r/bar", "r/bar/x", "r/bar/1"}; !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	if got := mustFind(t, n, "r/title").Name; got != "a" {
		t.Errorf("r/title Name = %q, want a", got)
	}
}

func recordsContext(rows *prop.Property[[]map[string]any]) *markup.Context {
	return &markup.Context{Values: map[string]any{"Rows": components.RecordsSource(rows)}}
}

const keyedList = `<ItemsView Items="{{.Rows}}" Key="ID"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>`

func TestItemsViewRowsKeepTheirIdsAcrossReorder(t *testing.T) {
	rows := prop.NewSource([]map[string]any{{"ID": "a", "Label": "A"}, {"ID": "b", "Label": "B"}, {"ID": "c", "Label": "C"}})
	ctx := recordsContext(rows)
	root, err := markup.Build(page(keyedList), ctx)
	if err != nil {
		t.Fatal(err)
	}
	before := Tree(root, nil)
	if got, want := ids(before), []string{"r", "r/k:a", "r/k:a/0", "r/k:b", "r/k:b/0", "r/k:c", "r/k:c/0"}; !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	rows.Set([]map[string]any{{"ID": "c", "Label": "C"}, {"ID": "a", "Label": "A"}, {"ID": "b", "Label": "B"}})
	after := Tree(root, nil)
	if got, want := ids(after), []string{"r", "r/k:c", "r/k:c/0", "r/k:a", "r/k:a/0", "r/k:b", "r/k:b/0"}; !slices.Equal(got, want) {
		t.Fatalf("after reorder ids = %v, want %v", got, want)
	}
	for _, id := range []string{"r/k:a/0", "r/k:b/0", "r/k:c/0"} {
		if b, a := mustFind(t, before, id), mustFind(t, after, id); b.Name != a.Name {
			t.Errorf("%s Name %q before, %q after: the id moved to another row", id, b.Name, a.Name)
		}
	}
	if got := mustFind(t, after, "r/k:a").Hints["key"]; got != "a" {
		t.Errorf("item key hint = %v, want a", got)
	}
}

// Ruling 9: a key segment and an index segment never collide, so a row
// keyed "0" is not the row at index 0.
func TestItemsViewKeyAndIndexSegmentsDiffer(t *testing.T) {
	rows := prop.NewSource([]map[string]any{{"ID": "0", "Label": "A"}, {"Label": "B"}})
	n, _ := buildTree(t, keyedList, recordsContext(rows))
	if got, want := ids(n), []string{"r", "r/k:0", "r/k:0/0", "r/i:1", "r/i:1/0"}; !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	if _, ok := mustFind(t, n, "r/i:1").Hints["key"]; ok {
		t.Error("an index-keyed item carries a key hint")
	}
}

// The tree holds every item of the source, not the terminal's window,
// and none of the terminal's own nodes (the realized rows, the selection
// highlight).
func TestTreeHasNoTerminalOnlyNodes(t *testing.T) {
	var list []map[string]any
	for _, l := range strings.Split("abcdefghij", "") {
		list = append(list, map[string]any{"ID": l, "Label": l})
	}
	rows := prop.NewSource(list)
	ctx := recordsContext(rows)
	ctx.Values["Sel"] = prop.NewSource(2)
	src := `<VStack><ItemsView Name="list" Items="{{.Rows}}" Key="ID" Selected="{{.Sel}}"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView></VStack>`
	root, err := markup.Build(page(src), ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Realize the terminal's window: three rows of ten.
	gooey.NewComposer(root, 10, 3).Frame()
	v := ctx.Named["list"].(*components.ItemsView)
	if k := len(v.ChildComponents()); k == 0 || k >= len(list) {
		t.Fatalf("terminal realized %d rows; the test needs a window smaller than the list", k)
	}
	n := Tree(root, namesOf(ctx))
	listNode := mustFind(t, n, "r/list")
	if len(listNode.Children) != len(list) {
		t.Fatalf("list has %d items, want every item of the source (%d)", len(listNode.Children), len(list))
	}
	for i, it := range listNode.Children {
		if it.Role != gooey.RoleItem {
			t.Errorf("list child %d role = %q, want item", i, it.Role)
		}
		if it.States.Selected != (i == 2) {
			t.Errorf("item %d Selected = %v", i, it.States.Selected)
		}
		if len(it.Children) != 1 || it.Children[0].Role != gooey.RoleText {
			t.Errorf("item %d children = %v, want the template's one text", i, ids(it))
		}
	}
	walkAll(n, func(x *Node) {
		if x.Role == gooey.RoleNone && len(x.Children) < 2 {
			t.Errorf("node %s has no role and %d children: it is not a node a client draws", x.ID, len(x.Children))
		}
		if x.Role != gooey.RoleNone && !slices.Contains(RoleSetV1, x.Role) {
			t.Errorf("node %s role %q is not in role set v1", x.ID, x.Role)
		}
	})
}

// A component with no role is folded into its one child, dropped when
// it has none, and a grouping node when it has several.
func TestRoleNoneIsFoldedOrGrouped(t *testing.T) {
	leaf := &plain{}
	one := &plain{kids: []gooey.Component{&components.Text{Content: components.Str("x")}}}
	two := &plain{kids: []gooey.Component{&components.Text{Content: components.Str("y")}, leaf, &components.Text{Content: components.Str("z")}}}
	root := &components.VStack{Children: []gooey.Component{one, leaf, two}}
	n := Tree(root, nil)
	if got, want := ids(n), []string{"r", "r/0", "r/2", "r/2/0", "r/2/2"}; !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	if got := mustFind(t, n, "r/0"); got.Role != gooey.RoleText || got.Name != "x" {
		t.Errorf("r/0 = %s %q, want the folded text x", got.Role, got.Name)
	}
	if got := mustFind(t, n, "r/2").Role; got != gooey.RoleNone {
		t.Errorf("r/2 role = %q, want a RoleNone group", got)
	}
}

type plain struct {
	gooey.Base
	kids []gooey.Component
}

func (p *plain) Measure(gooey.Size) gooey.Size      { return gooey.Size{} }
func (p *plain) Render(*gooey.Frame)                {}
func (p *plain) ChildComponents() []gooey.Component { return p.kids }

func walkAll(n *Node, fn func(*Node)) {
	fn(n)
	for _, c := range n.Children {
		walkAll(c, fn)
	}
}

func TestImageNodeCarriesBlobRefNotBytes(t *testing.T) {
	for name, body := range map[string]string{
		"Ref only":    `<Image Ref="{{.Blob}}" Cols="4" Rows="2"/>`,
		"Ref and Src": `<Image Src="{{.Logo}}" Ref="{{.Blob}}" Cols="4" Rows="2"/>`,
		"literal Ref": `<Image Ref="a.png" Cols="4" Rows="2"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			n, _ := buildTree(t, body, testContext())
			if n.Role != gooey.RoleImage {
				t.Fatalf("role = %q, want image", n.Role)
			}
			got, _ := json.Marshal(n.Value)
			if want := `{"mediaType":"image/png","name":"a.png"}`; string(got) != want {
				t.Fatalf("value = %s, want %s", got, want)
			}
			d := dump(t, n)
			for _, bad := range []string{"Pix", "Stride", "base64"} {
				if strings.Contains(d, bad) {
					t.Errorf("the image node carries %q: %s", bad, d)
				}
			}
		})
	}
}

// Ruling 1: each grid child carries its cell [row, col, rowSpan, colSpan].
func TestGridChildrenCarryTheirCell(t *testing.T) {
	n, _ := buildTree(t, `<Grid Rows="1*,1*" Cols="1*,1*,1*"><Text Grid.Row="1" Grid.Col="1" Grid.ColSpan="2">A</Text><Text>B</Text></Grid>`, testContext())
	if n.Hints["rows"] != 2 || n.Hints["columns"] != 3 {
		t.Errorf("grid hints = %v, want rows 2, columns 3", n.Hints)
	}
	for id, want := range map[string][]int{"r/0": {1, 1, 1, 2}, "r/1": {0, 0, 1, 1}} {
		got, _ := mustFind(t, n, id).Hints["cell"].([]int)
		if !slices.Equal(got, want) {
			t.Errorf("%s cell = %v, want %v", id, got, want)
		}
	}
}

// Ruling 4: Tabs gets one tab node per tab, named by its header, with
// the selected one marked and the tab's content as its child.
func TestTabsHaveATabNodePerTab(t *testing.T) {
	ctx := testContext()
	ctx.Values["Selected"].(*prop.Property[int]).Set(1)
	n, _ := buildTree(t, `<Tabs Selected="{{.Selected}}"><Tab Header="One"><Text>a</Text></Tab><Tab Header="Two"><Text>b</Text></Tab></Tabs>`, ctx)
	if n.Role != gooey.RoleTabs || len(n.Children) != 2 {
		t.Fatalf("tabs = %s with %d children, want tabs with 2", n.Role, len(n.Children))
	}
	for i, want := range []struct {
		name, content string
		selected      bool
	}{{"One", "a", false}, {"Two", "b", true}} {
		tab := n.Children[i]
		if tab.Role != gooey.RoleTab || tab.Name != want.name || tab.States.Selected != want.selected {
			t.Errorf("tab %d = %s %q selected=%v, want tab %q selected=%v", i, tab.Role, tab.Name, tab.States.Selected, want.name, want.selected)
		}
		if len(tab.Children) != 1 || tab.Children[0].Name != want.content {
			t.Errorf("tab %d children = %v, want the text %q", i, ids(tab), want.content)
		}
	}
}

// Ruling 5: a field's required, minLength, maxLength and pattern hints
// come from its Validate behaviour.
func TestFieldHintsComeFromValidate(t *testing.T) {
	n, _ := buildTree(t, `<TextBox Text="{{.Text}}"><Validate Required="true" MinLen="2" MaxLen="8" Pattern="^[a-z]+$"/></TextBox>`, testContext())
	got, _ := json.Marshal(n.Hints)
	if want := `{"kind":"text","maxLength":8,"minLength":2,"pattern":"^[a-z]+$","required":true}`; string(got) != want {
		t.Fatalf("hints = %s, want %s", got, want)
	}
	if n.States.Invalid == "" {
		t.Error("an empty required field is not Invalid")
	}
	plainField, _ := buildTree(t, `<TextBox Text="{{.Text}}"/>`, testContext())
	if got, _ := json.Marshal(plainField.Hints); string(got) != `{"kind":"text"}` {
		t.Errorf("a field with no Validate has hints %s", got)
	}
}

func TestNodesCarryTheirActions(t *testing.T) {
	n, _ := buildTree(t, everyRoleDoc, everyRoleContext())
	for id, want := range map[string][]Action{
		"r/title": nil,
		"r/1/1":   {{Kind: "invoke", Name: "Click"}},
		"r/2":     {{Kind: "set", Name: "Selected"}},
		"r/3":     {{Kind: "set", Name: "Text"}},
		"r/4":     nil,
	} {
		if got := mustFind(t, n, id).Actions; !slices.Equal(got, want) {
			t.Errorf("%s actions = %v, want %v", id, got, want)
		}
	}
}
