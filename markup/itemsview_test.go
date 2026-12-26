package markup

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

func inputEnter() input.KeyEvent      { return input.Named(input.KeyEnter) }
func inputDown() input.KeyEvent       { return input.Named(input.KeyDown) }
func inputRune(r rune) input.KeyEvent { return input.Rune(r) }

type post struct{ Title, Date string }

func postSource(items ...post) *prop.Property[[]post] { return prop.NewSource(items) }

func postItems(p *prop.Property[[]post]) *prop.Property[components.ItemSource] {
	return components.Items(p, func(x post) map[string]any {
		return map[string]any{"Title": x.Title, "Date": x.Date}
	})
}

func listCtx(p *prop.Property[[]post], extra map[string]any) *Context {
	vals := map[string]any{"Posts": postItems(p), "Sel": prop.NewSource(0)}
	for k, v := range extra {
		vals[k] = v
	}
	return &Context{
		Values: vals,
		Styles: map[string]render.Style{"dim": {Fg: render.RGB(120, 120, 120)}},
	}
}

const listPage = `<Gooey>
  <ItemsView Items="{{.Posts}}" Selected="{{.Sel}}">
    <ItemsView.ItemTemplate>
      <HStack Gap="1">
        <Text>{{.Title}}</Text>
        <Text Style="dim">{{.Date}}</Text>
      </HStack>
    </ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`

func TestPropertyElementBuildsATemplate(t *testing.T) {
	p := postSource(post{"first", "jan"}, post{"second", "feb"})
	w, err := Build([]byte(listPage), listCtx(p, nil))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := w.(*components.ItemsView)
	if !ok {
		t.Fatalf("root is %T, want *components.ItemsView", w)
	}
	c := gooey.NewComposer(v, 30, 4)
	f, _ := c.Frame()
	if got := lineOf(f.Cells, 0, 30); got != "first jan" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := lineOf(f.Cells, 1, 30); got != "second feb" {
		t.Fatalf("row 1 = %q", got)
	}
}

func lineOf(b *render.Buffer, y, w int) string {
	return strings.TrimRight(render.SpanText(b, 0, y, w), " ")
}

// The template is a FACTORY: one captured subtree, many instances, each
// bound to its own item.
func TestTemplateInstantiatesPerItem(t *testing.T) {
	p := postSource(post{"世界", "1"}, post{"abcd", "2"}, post{"c", "3"})
	w, err := Build([]byte(listPage), listCtx(p, nil))
	if err != nil {
		t.Fatal(err)
	}
	c := gooey.NewComposer(w, 30, 3)
	f, _ := c.Frame()
	for i, want := range []string{"世界 1", "abcd 2", "c 3"} {
		if got := lineOf(f.Cells, i, 30); got != want {
			t.Fatalf("row %d = %q, want %q", i, got, want)
		}
	}
}

// Per-item context isolation, the UserControl rule applied per row: dot
// is the ITEM, so the page's own values are not in scope inside a
// template and referring to one is a load error.
func TestTemplateContextIsIsolatedFromThePage(t *testing.T) {
	p := postSource(post{"a", "1"})
	src := `<Gooey>
  <ItemsView Items="{{.Posts}}">
    <ItemsView.ItemTemplate>
      <Text>{{.PageOnly}}</Text>
    </ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	ctx := listCtx(p, map[string]any{"PageOnly": prop.NewSource("leaked")})
	_, err := Build([]byte(src), ctx)
	if err == nil {
		t.Fatal("a template resolved a PAGE value; item contexts must be isolated")
	}
	if !strings.Contains(err.Error(), "PageOnly") {
		t.Fatalf("error = %v, want it to name the unresolvable path", err)
	}
}

// Bindings inside a template are checked at LOAD, like every other
// binding in the document — as long as there is an item to check against.
func TestTemplateBindingTypoFailsTheLoad(t *testing.T) {
	p := postSource(post{"a", "1"})
	src := `<Gooey>
  <ItemsView Items="{{.Posts}}">
    <ItemsView.ItemTemplate><Text>{{.Titel}}</Text></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	_, err := Build([]byte(src), listCtx(p, nil))
	if err == nil || !strings.Contains(err.Error(), "Titel") {
		t.Fatalf("err = %v, want a load error naming the bad path", err)
	}
}

func TestTemplateMayPlaceRegisteredComponents(t *testing.T) {
	p := postSource(post{"a", "1"}, post{"b", "2"})
	built := 0
	ctx := listCtx(p, nil)
	ctx.Components = map[string]Builder{
		"Badge": func(e Element, c *Context) (gooey.Component, error) {
			built++
			label, err := bindText(e.Attrs["Text"], c)
			if err != nil {
				return nil, err
			}
			return &components.Text{Content: label}, nil
		},
	}
	src := `<Gooey>
  <ItemsView Items="{{.Posts}}">
    <ItemsView.ItemTemplate><Badge Text="[{{.Title}}]"/></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	w, err := Build([]byte(src), ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := gooey.NewComposer(w, 20, 2)
	f, _ := c.Frame()
	if got := lineOf(f.Cells, 0, 20); got != "[a]" {
		t.Fatalf("row 0 = %q — a registered component did not compose inside the template", got)
	}
	if built < 2 {
		t.Fatalf("the registered builder ran %d times, want one per realized row", built)
	}
}

func TestActivateAndSelectedBind(t *testing.T) {
	p := postSource(post{"a", "1"}, post{"b", "2"})
	opened := 0
	ctx := listCtx(p, map[string]any{"Open": gooey.Command(func() { opened++ })})
	src := `<Gooey>
  <ItemsView Items="{{.Posts}}" Selected="{{.Sel}}" Activate="{{.Open}}">
    <ItemsView.ItemTemplate><Text>{{.Title}}</Text></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	w, err := Build([]byte(src), ctx)
	if err != nil {
		t.Fatal(err)
	}
	v := w.(*components.ItemsView)
	c := gooey.NewComposer(v, 20, 2)
	c.Frame()
	if !c.HandleKey(inputEnter()) {
		t.Fatal("enter was not routed to the focused ItemsView")
	}
	if opened != 1 {
		t.Fatalf("Activate ran %d times, want 1", opened)
	}
	sel := ctx.Values["Sel"].(*prop.Property[int])
	c.HandleKey(inputDown())
	if sel.Get() != 1 {
		t.Fatalf("Selected = %d after ↓, want 1 — the binding is not shared with the viewmodel", sel.Get())
	}
}

func TestSelectionChangedBindsAndFiresOnAViewMove(t *testing.T) {
	p := postSource(post{"a", "1"}, post{"b", "2"})
	changed := 0
	ctx := listCtx(p, map[string]any{"Reset": gooey.Command(func() { changed++ })})
	src := `<Gooey>
  <ItemsView Items="{{.Posts}}" Selected="{{.Sel}}" SelectionChanged="{{.Reset}}">
    <ItemsView.ItemTemplate><Text>{{.Title}}</Text></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	w, err := Build([]byte(src), ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := gooey.NewComposer(w, 20, 2)
	c.Frame()
	c.HandleKey(inputDown())
	if changed != 1 {
		t.Fatalf("SelectionChanged ran %d times after ↓, want 1", changed)
	}
}

func TestFocusableFalseTakesTheViewOutOfTheTabOrder(t *testing.T) {
	p := postSource(post{"a", "1"})
	src := `<Gooey>
  <ItemsView Items="{{.Posts}}" Selected="{{.Sel}}" Focusable="false">
    <ItemsView.ItemTemplate><Text>{{.Title}}</Text></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	w, err := Build([]byte(src), listCtx(p, nil))
	if err != nil {
		t.Fatal(err)
	}
	if w.(*components.ItemsView).AcceptsFocus() {
		t.Fatal(`Focusable="false" left the view in the tab order`)
	}

	bad := `<Gooey>
  <ItemsView Items="{{.Posts}}" Focusable="nope">
    <ItemsView.ItemTemplate><Text>{{.Title}}</Text></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	if _, err := Build([]byte(bad), listCtx(p, nil)); err == nil || !strings.Contains(err.Error(), "Focusable") {
		t.Fatalf("err = %v, want a load error naming Focusable", err)
	}
}

// A template that names the reserved value takes the selection visual
// over; otherwise the view draws the house highlight.
func TestTemplateMentioningSelectedSuppressesTheHouseHighlight(t *testing.T) {
	p := postSource(post{"a", "1"})
	plain, err := Build([]byte(listPage), listCtx(p, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !plain.(*components.ItemsView).Highlight {
		t.Fatal("a template that ignores _selected must get the house highlight")
	}

	src := `<Gooey>
  <ItemsView Items="{{.Posts}}" Selected="{{.Sel}}">
    <ItemsView.ItemTemplate><Checkbox Checked="{{._selected}}" Label="{{.Title}}"/></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	custom, err := Build([]byte(src), listCtx(p, nil))
	if err != nil {
		t.Fatal(err)
	}
	if custom.(*components.ItemsView).Highlight {
		t.Fatal("a template that binds _selected must suppress the house highlight")
	}
}

func TestPropertyElementErrors(t *testing.T) {
	p := postSource(post{"a", "1"})
	cases := []struct {
		name, src, want string
	}{{
		name: "on an element that does not accept them",
		src:  `<Gooey><VStack><VStack.ItemTemplate><Text>x</Text></VStack.ItemTemplate></VStack></Gooey>`,
		want: "does not accept the property element",
	}, {
		name: "naming an owner that is not the parent",
		src:  `<Gooey><VStack><Grid.ItemTemplate><Text>x</Text></Grid.ItemTemplate></VStack></Gooey>`,
		want: "is a property of <Grid>",
	}, {
		name: "given twice",
		src: `<Gooey><ItemsView Items="{{.Posts}}">
			<ItemsView.ItemTemplate><Text>a</Text></ItemsView.ItemTemplate>
			<ItemsView.ItemTemplate><Text>b</Text></ItemsView.ItemTemplate>
		</ItemsView></Gooey>`,
		want: "given twice",
	}, {
		name: "carrying attributes",
		src:  `<Gooey><ItemsView Items="{{.Posts}}"><ItemsView.ItemTemplate Width="3"><Text>a</Text></ItemsView.ItemTemplate></ItemsView></Gooey>`,
		want: "takes no attributes",
	}, {
		name: "with more than one child",
		src: `<Gooey><ItemsView Items="{{.Posts}}"><ItemsView.ItemTemplate>
			<Text>a</Text><Text>b</Text>
		</ItemsView.ItemTemplate></ItemsView></Gooey>`,
		want: "exactly one child element",
	}, {
		name: "missing altogether",
		src:  `<Gooey><ItemsView Items="{{.Posts}}"/></Gooey>`,
		want: "needs an <ItemsView.ItemTemplate>",
	}, {
		name: "with visual children beside the template",
		src: `<Gooey><ItemsView Items="{{.Posts}}">
			<ItemsView.ItemTemplate><Text>a</Text></ItemsView.ItemTemplate>
			<Text>stray</Text>
		</ItemsView></Gooey>`,
		want: "takes no visual children",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Build([]byte(tc.src), listCtx(p, nil))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestItemsAttributeMustBeAnItemSource(t *testing.T) {
	src := `<Gooey>
  <ItemsView Items="{{.NotASource}}">
    <ItemsView.ItemTemplate><Text>{{.Title}}</Text></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`
	ctx := &Context{Values: map[string]any{"NotASource": prop.NewSource("nope")}}
	_, err := Build([]byte(src), ctx)
	if err == nil || !strings.Contains(err.Error(), "ItemSource") {
		t.Fatalf("err = %v, want both types named", err)
	}
}

func TestKeyBindingStillAttachesToAnItemsView(t *testing.T) {
	p := postSource(post{"a", "1"})
	hit := 0
	ctx := listCtx(p, map[string]any{"Refresh": gooey.Command(func() { hit++ })})
	src := `<Gooey>
  <ItemsView Items="{{.Posts}}" Selected="{{.Sel}}">
    <ItemsView.ItemTemplate><Text>{{.Title}}</Text></ItemsView.ItemTemplate>
    <KeyBinding Gesture="r" Command="{{.Refresh}}"/>
  </ItemsView>
</Gooey>`
	w, err := Build([]byte(src), ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := gooey.NewComposer(w, 20, 2)
	c.Frame()
	c.HandleKey(inputRune('r'))
	if hit != 1 {
		t.Fatalf("the attached KeyBinding fired %d times, want 1", hit)
	}
}

// TestItemsViewKeyAttribute: Key is read as a literal field name, and a
// bound value is refused rather than used as the field's name.
func TestItemsViewKeyAttribute(t *testing.T) {
	rows := prop.NewSource([]map[string]any{{"Id": "a", "Title": "one"}, {"Id": "b", "Title": "two"}})
	ctx := &Context{Values: map[string]any{"Rows": components.RecordsSource(rows)}}
	page := func(key string) string {
		return `<Gooey><ItemsView Items="{{.Rows}}" Key="` + key + `"><ItemsView.ItemTemplate><Text>{{.Title}}</Text></ItemsView.ItemTemplate></ItemsView></Gooey>`
	}
	w, err := Build([]byte(page("Id")), ctx)
	if err != nil {
		t.Fatal(err)
	}
	v := w.(*components.ItemsView)
	if v.Key != "Id" || v.RowKey(1) != "b" {
		t.Fatalf("Key = %q, RowKey(1) = %q; want Id, b", v.Key, v.RowKey(1))
	}
	if _, err := Build([]byte(page("{{.K}}")), ctx); err == nil || !strings.Contains(err.Error(), "Key") {
		t.Fatalf("a bound Key loaded: %v", err)
	}
}

// rowCards is a page whose rows each place a control with a declared
// surface. The list holds n items in a window of four rows.
func rowCards(t *testing.T, n int, page string) (*prop.Property[[]post], *Context, *components.ItemsView, *gooey.Composer) {
	t.Helper()
	posts := make([]post, n)
	for i := range posts {
		posts[i] = post{Title: "t" + strconv.Itoa(i)}
	}
	p := postSource(posts...)
	ctx := listCtx(p, nil)
	ctx.Includes = fstest.MapFS{
		"card.gooey": {Data: []byte(`<Gooey xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="Title" Type="string"/>
  <Text>{{.Title}}</Text>
</Gooey>`)},
		"list.gooey": {Data: []byte(`<Gooey xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="Posts" Type="any"/>
  <x:Property Name="Sel" Type="int"/>
  <ItemsView Name="L" Items="{{.Posts}}" Selected="{{.Sel}}">
    <ItemsView.ItemTemplate><Card Title="{{.Title}}"/></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`)},
	}
	w, err := Build([]byte(page), ctx)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := w.(*components.ItemsView)
	if !ok {
		t.Fatalf("root is %T, want *components.ItemsView", w)
	}
	return p, ctx, v, gooey.NewComposer(w, 20, 4)
}

const cardRows = `<Gooey>
  <ItemsView Items="{{.Posts}}" Selected="{{.Sel}}">
    <ItemsView.ItemTemplate><Card Title="{{.Title}}"/></ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`

// declaredTitles is the Title of every card.gooey entry in ctx.Declared,
// sorted, after checking that each entry's component is in the tree at
// root: an entry for one that is not is a row the registry kept alive.
func declaredTitles(t *testing.T, ctx *Context, root gooey.Component) []string {
	t.Helper()
	live := map[gooey.Component]bool{}
	var walk func(gooey.Component)
	walk = func(w gooey.Component) {
		live[w] = true
		if c, ok := w.(gooey.Container); ok {
			for _, ch := range c.ChildComponents() {
				walk(ch)
			}
		}
	}
	walk(root)
	var out []string
	for w, ds := range ctx.Declared {
		if ds.Control != "card.gooey" {
			continue
		}
		title := ds.Props[0].Handle.(*prop.Property[string]).Get()
		if !live[w] {
			t.Errorf("Declared holds the control of row %q, which is not in the tree", title)
		}
		out = append(out, title)
	}
	slices.Sort(out)
	return out
}

// TestARowsDeclaredSurfaceIsPageWideWhileTheRowIs is #512: a control in an
// item template is in the page's Declared for exactly as long as its row is
// realized, however the row goes.
func TestARowsDeclaredSurfaceIsPageWideWhileTheRowIs(t *testing.T) {
	for name, page := range map[string]string{
		"a list on the page": cardRows,
		"a list in a control": `<Gooey xmlns:x="wonderforge.io/gooey/x">
  <List Posts="{{.Posts}}" Sel="{{.Sel}}"/>
</Gooey>`,
	} {
		t.Run(name, func(t *testing.T) {
			p, ctx, v, c := rowCards(t, 40, page)
			check := func(when string, want ...string) {
				t.Helper()
				if got := declaredTitles(t, ctx, v); !slices.Equal(got, want) {
					t.Errorf("%s: Declared has the rows %v, want %v", when, got, want)
				}
			}
			// The row that Validate builds at load is thrown away.
			check("after the load")
			c.Frame()
			check("first frame", "t0", "t1", "t2", "t3")

			for i := range 40 {
				v.Selected.Set(i)
				c.Frame()
			}
			check("scrolled to the end", "t36", "t37", "t38", "t39")

			// The first two rows of the new window are at indexes that the
			// old one did not hold, and the list is shorter than it.
			p.Set([]post{{Title: "a"}, {Title: "b"}})
			c.Frame()
			check("a shorter list", "a", "b")
			p.Set(nil)
			c.Frame()
			check("an empty list")
		})
	}
}

// BuildItem's instance never becomes a row, so it leaves nothing behind.
func TestABuiltItemLeavesNoDeclaredSurface(t *testing.T) {
	_, ctx, v, c := rowCards(t, 10, cardRows)
	c.Frame()
	for i := range 10 {
		if _, err := v.BuildItem(i); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := declaredTitles(t, ctx, v), []string{"t0", "t1", "t2", "t3"}; !slices.Equal(got, want) {
		t.Errorf("Declared has the rows %v, want the realized ones %v", got, want)
	}
}

// TestARowTakesItsInnerRowsSurfacesWithIt: the list inside a row is not
// told that the row is gone, so the row has to answer for its rows.
func TestARowTakesItsInnerRowsSurfacesWithIt(t *testing.T) {
	type group struct {
		posts *prop.Property[components.ItemSource]
	}
	groups := make([]group, 6)
	for i := range groups {
		id := strconv.Itoa(i)
		groups[i] = group{postItems(postSource(post{Title: id + "a"}, post{Title: id + "b"}))}
	}
	src := prop.NewSource(groups)
	_, ctx, _, _ := rowCards(t, 0, cardRows)
	ctx.Values["Groups"] = components.Items(src, func(g group) map[string]any {
		return map[string]any{"Posts": g.posts}
	})
	w, err := Build([]byte(`<Gooey>
  <ItemsView Items="{{.Groups}}" Selected="{{.Sel}}">
    <ItemsView.ItemTemplate>
      <ItemsView Items="{{.Posts}}" Height="2">
        <ItemsView.ItemTemplate><Card Title="{{.Title}}"/></ItemsView.ItemTemplate>
      </ItemsView>
    </ItemsView.ItemTemplate>
  </ItemsView>
</Gooey>`), ctx)
	if err != nil {
		t.Fatal(err)
	}
	v := w.(*components.ItemsView)
	c := gooey.NewComposer(v, 20, 4)
	c.Frame()
	if got, want := declaredTitles(t, ctx, v), []string{"0a", "0b", "1a", "1b"}; !slices.Equal(got, want) {
		t.Fatalf("first frame: Declared has the rows %v, want %v", got, want)
	}
	for i := range groups {
		v.Selected.Set(i)
		c.Frame()
	}
	if got, want := declaredTitles(t, ctx, v), []string{"4a", "4b", "5a", "5b"}; !slices.Equal(got, want) {
		t.Errorf("scrolled to the end: Declared has the rows %v, want %v", got, want)
	}

	// A list in an instance that is no row registers nothing, however
	// late it builds its own.
	row, err := v.BuildItem(0)
	if err != nil {
		t.Fatal(err)
	}
	gooey.NewComposer(row, 20, 2).Frame()
	if got, want := declaredTitles(t, ctx, v), []string{"4a", "4b", "5a", "5b"}; !slices.Equal(got, want) {
		t.Errorf("after BuildItem: Declared has the rows %v, want %v", got, want)
	}
}
