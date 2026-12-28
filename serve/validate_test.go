package serve

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

func testContext() *markup.Context {
	return &markup.Context{Values: map[string]any{
		"Text":     prop.NewSource(""),
		"Checked":  prop.NewSource(false),
		"Selected": prop.NewSource(0),
		"Value":    prop.NewSource(5),
		"Logo":     prop.NewSource[image.Image](image.NewNRGBA(image.Rect(0, 0, 1, 1))),
		"Blob":     prop.NewSource("a.png"),
		"Items":    components.Items(prop.NewSource([]string{"a", "b"}), func(s string) map[string]any { return map[string]any{"Label": s} }),
	}}
}

func page(body string) []byte { return []byte("<Gooey>" + body + "</Gooey>") }

func TestValidateAcceptsEveryRoleSetElement(t *testing.T) {
	docs := map[string]string{
		"VStack":      `<VStack><Text>a</Text></VStack>`,
		"HStack":      `<HStack><Text>a</Text></HStack>`,
		"Grid":        `<Grid Rows="1" Cols="1*"><Text Grid.Row="0" Grid.Col="0">A</Text></Grid>`,
		"Border":      `<Border Title="t"><Text>a</Text></Border>`,
		"Tabs":        `<Tabs><Tab Header="One"><Text>a</Text></Tab></Tabs>`,
		"Text":        `<Text>a</Text>`,
		"Button":      `<Button Content="Go"/>`,
		"Checkbox":    `<Checkbox Label="c" Checked="{{.Checked}}"/>`,
		"Toggle":      `<Toggle Label="c" Checked="{{.Checked}}"/>`,
		"Segmented":   `<Segmented Options="One,Two" Selected="{{.Selected}}"/>`,
		"TextBox":     `<TextBox Text="{{.Text}}"/>`,
		"ProgressBar": `<ProgressBar Value="{{.Value}}"/>`,
		"Gauge":       `<Gauge Value="{{.Value}}"/>`,
		"Spinner":     `<Spinner/>`,
		"ItemsView":   `<ItemsView Items="{{.Items}}"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>`,
	}
	for name, body := range docs {
		t.Run(name, func(t *testing.T) {
			for _, k := range []Kind{KindPage, KindSheet} {
				if err := Validate(page(body), k, testContext()); err != nil {
					t.Fatalf("%s as %s: %v", name, k, err)
				}
			}
		})
	}
}

func TestValidateRefusesTerminalOnlyElements(t *testing.T) {
	docs := map[string]string{
		"Canvas":         `<Canvas/>`,
		"KeyBinding":     `<VStack><KeyBinding Key="ctrl+s"/></VStack>`,
		"MenuBar":        `<MenuBar/>`,
		"Companion":      `<VStack><Companion/></VStack>`,
		"FileWatcher":    `<VStack><FileWatcher/></VStack>`,
		"ColorPicker":    `<ColorPicker/>`,
		"Sparkline":      `<Sparkline/>`,
		"ToastHost":      `<ToastHost/>`,
		"Tooltip":        `<Button Content="a"><Tooltip Text="t"/></Button>`,
		"AdornmentLayer": `<AdornmentLayer/>`,
		"DragGhost":      `<DragGhost/>`,
		"StatusBar":      `<StatusBar/>`,
		"ButtonBar":      `<ButtonBar><Button Content="a"/></ButtonBar>`,
		"TypeAhead":      `<ItemsView Items="{{.Items}}"><TypeAhead/></ItemsView>`,
		"Timer":          `<VStack><Timer/></VStack>`,
	}
	for name, body := range docs {
		t.Run(name, func(t *testing.T) {
			err := Validate(page(body), KindPage, testContext())
			if err == nil {
				t.Fatalf("<%s> was accepted", name)
			}
			if !strings.Contains(err.Error(), "<"+name+">") || !strings.Contains(err.Error(), "not in role set") {
				t.Fatalf("error does not name the element and the rule: %v", err)
			}
		})
	}
}

func TestValidateRefusesTheTooltipAttribute(t *testing.T) {
	err := Validate(page(`<Button Content="a" Tooltip="t"/>`), KindPage, testContext())
	if err == nil || !strings.Contains(err.Error(), "Tooltip") {
		t.Fatalf("got %v", err)
	}
}

func TestValidateNotificationShape(t *testing.T) {
	ok := `<VStack><Text>Title</Text><Text>Body</Text><Image Src="{{.Logo}}" Ref="{{.Blob}}" Cols="4" Rows="2"/><ProgressBar Value="{{.Value}}"/>` +
		`<HStack><Button Content="a"/><Button Content="b"/><Button Content="c"/></HStack></VStack>`
	if err := Validate(page(ok), KindNotification, testContext()); err != nil {
		t.Fatalf("a full notification: %v", err)
	}
	bad := map[string]struct{ body, want string }{
		"four buttons": {`<VStack><Text>T</Text><Button Content="1"/><Button Content="2"/><Button Content="3"/><Button Content="4"/></VStack>`, "<Button>"},
		"two bodies":   {`<VStack><Text>T</Text><Text>B</Text><Text>B2</Text></VStack>`, "<Text>"},
		"two images":   {`<VStack><Text>T</Text><Image Src="{{.Logo}}" Ref="{{.Blob}}" Cols="4" Rows="2"/><Image Src="{{.Logo}}" Ref="{{.Blob}}" Cols="4" Rows="2"/></VStack>`, "<Image>"},
		"two progress": {`<VStack><Text>T</Text><ProgressBar Value="{{.Value}}"/><ProgressBar Value="{{.Value}}"/></VStack>`, "<ProgressBar>"},
		"no title":     {`<VStack><Button Content="a"/></VStack>`, "title"},
		"a field":      {`<VStack><Text>T</Text><TextBox Text="{{.Text}}"/></VStack>`, "<TextBox>"},
	}
	for name, c := range bad {
		t.Run(name, func(t *testing.T) {
			err := Validate(page(c.body), KindNotification, testContext())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error naming %s", err, c.want)
			}
			if err := Validate(page(c.body), KindPage, testContext()); err != nil && name != "no title" {
				t.Fatalf("the same markup as a page: %v", err)
			}
		})
	}
}

func TestValidateAllowsMetaElements(t *testing.T) {
	src := []byte(`<Gooey><Gooey.Resources><Resource Key="n" Type="int" Value="1"/>` +
		`<Style Key="hot"><Setter Property="Bold" Value="true"/></Style></Gooey.Resources>` +
		`<TextBox Text="{{.Text}}"><TextBox.Behaviors><Validate Required="true"/></TextBox.Behaviors></TextBox></Gooey>`)
	if err := Validate(src, KindPage, testContext()); err != nil {
		t.Fatal(err)
	}
}

func TestValidateStyledNotification(t *testing.T) {
	src := []byte(`<Gooey><Gooey.Resources><Style Key="hot"><Setter Property="Bold" Value="true"/></Style></Gooey.Resources>` +
		`<VStack><Text Style="hot">Title</Text><Text>Body</Text></VStack></Gooey>`)
	if err := Validate(src, KindNotification, testContext()); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRefusesWhatIsNotAllowlisted(t *testing.T) {
	inc := fstest.MapFS{"card.gooey": {Data: []byte(`<Gooey><Text>c</Text></Gooey>`)}}
	card := func(markup.Element, *markup.Context) (gooey.Component, error) { return &components.Text{}, nil }
	cases := map[string]struct {
		body string
		mod  func(*markup.Context)
		want string
	}{
		"Include": {`<Card/>`, func(c *markup.Context) { c.Includes = inc }, "an Include"},
		"UserControl": {`<Card/>`, func(c *markup.Context) {
			c.Components = map[string]markup.Builder{"Card": markup.UserControl(inc, "card.gooey", nil)}
		}, "UserControl"},
		"host element":              {`<Card/>`, func(c *markup.Context) { c.Components = map[string]markup.Builder{"Card": card} }, "host-registered"},
		"shadowed Text":             {`<Text>a</Text>`, func(c *markup.Context) { c.Components = map[string]markup.Builder{"Text": card} }, "host-registered"},
		"unlisted":                  {`<ColorPicker/>`, nil, "<ColorPicker>"},
		"Slider":                    {`<Slider/>`, nil, "<Slider>"},
		"ValidationMarker":          {`<ValidationMarker/>`, nil, "<ValidationMarker>"},
		"other namespace":           {`<net:Text xmlns:net="urn:x">a</net:Text>`, nil, "namespace"},
		"unlisted property element": {`<VStack><VStack.Tooltips><Text>a</Text></VStack.Tooltips></VStack>`, nil, "property element"},
		"behaviour":                 {`<Button Content="a"><Button.Behaviors><KeyBinding Gesture="ctrl+s"/></Button.Behaviors></Button>`, nil, "<KeyBinding>"},
		"file Src":                  {`<Image Src="secret.png" Cols="2" Rows="1"/>`, nil, "file path"},
		"a namespace Src":           {`<Image Src="{{chart:Line .Prices}}" Cols="2" Rows="1"/>`, nil, "a namespace's picture"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := testContext()
			if c.mod != nil {
				c.mod(ctx)
			}
			for _, k := range []Kind{KindPage, KindSheet, KindNotification} {
				err := Validate(page(c.body), k, ctx)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("%s: got %v, want an error with %q", k, err, c.want)
				}
			}
		})
	}
}

func TestValidateSyntaxErrorPassesThrough(t *testing.T) {
	_, want := markup.Parse([]byte(`<Gooey><Text></Gooey>`))
	if want == nil {
		t.Fatal("fixture parses")
	}
	if got := Validate([]byte(`<Gooey><Text></Gooey>`), KindPage, testContext()); got == nil || got.Error() != want.Error() {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestValidateMissingValueIsALoadError(t *testing.T) {
	err := Validate(page(`<Text>{{.Nope}}</Text>`), KindPage, &markup.Context{Values: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "not found in context") {
		t.Fatalf("got %v", err)
	}
}

func TestRoleSetV1HasEveryRoleButNone(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range RoleSetV1() {
		if r == "" || seen[string(r)] {
			t.Fatalf("role %q empty or repeated", r)
		}
		seen[string(r)] = true
	}
	for _, r := range []string{"stack", "grid", "group", "tabs", "tab", "text", "button", "check", "choice", "field", "image", "progress", "list", "item"} {
		if !seen[r] {
			t.Errorf("role %s missing", r)
		}
	}
	if RoleSetVersion != 2 {
		t.Fatalf("RoleSetVersion = %d, want 2", RoleSetVersion)
	}
	for _, name := range gooey.StyleTokens() {
		if _, ok := components.TokenStyle(name); !ok {
			t.Errorf("the style token %s has no look in a terminal", name)
		}
	}
	got := RoleSetV1()
	got[0] = "changed"
	if RoleSetV1()[0] != gooey.RoleStack {
		t.Fatal("changing the returned slice changed the role set")
	}
}

// noop is a handler provider whose commands do nothing.
var noop = markup.HandlerFunc(func(*markup.Call) (gooey.Command, error) { return func() {}, nil })

func TestValidateRefusesUngrantedNamespaces(t *testing.T) {
	const grantedURI, globalURI, valueURI = "urn:test:serve-granted", "urn:test:serve-global", "urn:test:serve-value"
	markup.RegisterHandlers(globalURI, noop)
	t.Cleanup(func() { markup.RegisterHandlers(globalURI, nil) })
	markup.RegisterValues(valueURI, markup.ValueFunc(func(*markup.Call) (*prop.Property[string], error) { return prop.NewSource("v"), nil }))
	t.Cleanup(func() { markup.RegisterValues(valueURI, nil) })
	ctx := func() *markup.Context {
		c := testContext()
		c.Dispatcher = gooey.NewDispatcher()
		c.Providers = map[string]markup.HandlerProvider{grantedURI: noop}
		return c
	}

	ok := map[string]string{
		"a granted namespace": `<Gooey xmlns:g="` + grantedURI + `"><Button Content="go" Click="{{g:Go}}"/></Gooey>`,
	}
	for name, doc := range ok {
		if err := Validate([]byte(doc), KindPage, ctx()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	bad := map[string]struct{ doc, want string }{
		"a global handler namespace": {`<Gooey xmlns:sh="` + globalURI + `"><Button Content="go" Click="{{sh:Run}}"/></Gooey>`, `xmlns:sh="` + globalURI + `"`},
		"a value namespace":          {`<Gooey xmlns:v="` + valueURI + `"><Text>{{v:Get}}</Text></Gooey>`, `xmlns:v="` + valueURI + `"`},
		"an unused declaration":      {`<Gooey><VStack xmlns:sh="` + globalURI + `"><Text>a</Text></VStack></Gooey>`, `xmlns:sh=`},
		"the x namespace":            {`<Gooey xmlns:x="` + markup.XNamespace + `"><Text>a</Text></Gooey>`, `xmlns:x="` + markup.XNamespace + `"`},
		"an undeclared prefix":       {`<Gooey><Button Content="go" Click="{{sh:Run}}"/></Gooey>`, `the prefix "sh"`},
		"a call in text":             {`<Gooey xmlns:g="` + grantedURI + `"><Text>{{g:Go}}</Text></Gooey>`, "value position"},
		"a call in an attribute":     {`<Gooey xmlns:g="` + grantedURI + `"><Button Content="{{g:Go}}"/></Gooey>`, "value position"},
	}
	for name, c := range bad {
		err := Validate([]byte(c.doc), KindPage, ctx())
		if err == nil || !strings.HasPrefix(err.Error(), "serve: ") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want a serve refusal with %q", name, err, c.want)
		}
	}
}

// A value namespace registered process-wide must not reach served text,
// even under a URI the context grants as a handler namespace.
func TestValidateRefusesAGlobalValueUnderAGrantedURI(t *testing.T) {
	const uri = "urn:test:serve-both"
	markup.RegisterValues(uri, markup.ValueFunc(func(*markup.Call) (*prop.Property[string], error) { return prop.NewSource("v"), nil }))
	t.Cleanup(func() { markup.RegisterValues(uri, nil) })
	ctx := testContext()
	ctx.Providers = map[string]markup.HandlerProvider{uri: noop}
	doc := []byte(`<Gooey xmlns:b="` + uri + `"><Text>{{b:Get}}</Text></Gooey>`)
	if _, err := markup.Build(doc, testContext()); err != nil {
		t.Fatalf("fixture: markup builds the call: %v", err)
	}
	err := Validate(doc, KindPage, ctx)
	if err == nil || !strings.Contains(err.Error(), "value position") {
		t.Fatalf("got %v, want the value-position refusal", err)
	}
}

func TestValidateRefusesBareEventNames(t *testing.T) {
	saved := 0
	ctx := testContext()
	ctx.Handlers = map[string]gooey.Action{"Save": gooey.Command(func() { saved++ })}
	ctx.Values["Save"] = gooey.Command(func() { saved++ })
	if _, err := markup.Build(page(`<Button Content="s" Click="Save"/>`), ctx); err != nil {
		t.Fatalf("fixture: markup resolves the bare name: %v", err)
	}
	for _, body := range []string{
		`<Button Content="s" Click="Save"/>`,
		`<ItemsView Items="{{.Items}}" Activate="Save"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>`,
		`<TextBox Text="{{.Text}}" Changed="Save"/>`,
	} {
		err := Validate(page(body), KindPage, ctx)
		if err == nil || !strings.Contains(err.Error(), "code-behind handler") {
			t.Errorf("%s: got %v, want the code-behind refusal", body, err)
		}
	}
	if err := Validate(page(`<Button Content="s" Click="{{.Save}}"/>`), KindPage, ctx); err != nil {
		t.Fatalf("a bound event: %v", err)
	}
}

// buildImage reads a Src that markup.IsBinding refuses as a file path,
// whatever braces it carries, so Validate refuses it too.
func TestValidateRefusesABraceSrcThatIsAPath(t *testing.T) {
	if markup.IsBinding("{{ x }}") {
		t.Fatal("fixture: {{ x }} is a binding")
	}
	err := Validate(page(`<Image Src="{{ x }}" Cols="2" Rows="1"/>`), KindPage, testContext())
	if err == nil || !strings.Contains(err.Error(), "file path") {
		t.Fatalf("got %v, want the file-path refusal", err)
	}
}

// Markup resolves a built-in name before the Includes convention, so an
// Include file named after a role element does not shadow it.
func TestValidateAllowsAnIncludeNamedAfterABuiltIn(t *testing.T) {
	ctx := testContext()
	ctx.Includes = fstest.MapFS{"text.gooey": {Data: []byte(`<Gooey><Button Content="x"/></Gooey>`)}}
	if err := Validate(page(`<Text>a</Text>`), KindPage, ctx); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRefusesAnUnknownKind(t *testing.T) {
	for _, k := range []Kind{"", "Page", "dialog"} {
		err := Validate(page(`<Text>a</Text>`), k, testContext())
		if err == nil || !strings.Contains(err.Error(), "not a surface kind") {
			t.Errorf("kind %q: got %v, want the unknown-kind refusal", k, err)
		}
	}
}

// Ruling 14: a served Name identifies one node, so a Name given twice is
// refused.
func TestValidateRefusesDuplicateNames(t *testing.T) {
	dup := `<VStack><Text Name="a">x</Text><HStack><Text Name="a">y</Text></HStack></VStack>`
	err := Validate(page(dup), KindPage, testContext())
	if err == nil || !strings.Contains(err.Error(), `Name "a" is given twice`) {
		t.Fatalf("err = %v, want the duplicate Name refusal", err)
	}
	if err := Validate(page(`<VStack><Text Name="a">x</Text><Text Name="b">y</Text></VStack>`), KindPage, testContext()); err != nil {
		t.Fatalf("distinct Names refused: %v", err)
	}
}

// Ruling 33: inputs inside an ItemsView row are read-only in role set v1.
// An ItemTemplate may not hold an input that carries its value
// attribute, nor a handler that delivers into a property; the same
// markup outside a row is accepted, and a row may still hold text, a
// button and a nested list.
func TestValidateRefusesRowInputs(t *testing.T) {
	ctx := func() *markup.Context {
		c := testContext()
		c.Providers = map[string]markup.HandlerProvider{"urn:nfc": nfcStub{}}
		c.Dispatcher = gooey.NewDispatcher()
		sub := components.Items(prop.NewSource([]string{"x"}), func(s string) map[string]any { return map[string]any{"Label": s} })
		c.Values["Items"] = components.Items(prop.NewSource([]string{"a", "b"}), func(s string) map[string]any {
			return map[string]any{"Label": s, "Sub": sub}
		})
		return c
	}
	row := func(inner string) string {
		return `<ItemsView Items="{{.Items}}"><ItemsView.ItemTemplate>` + inner + `</ItemsView.ItemTemplate></ItemsView>`
	}
	doc := func(body string) []byte {
		return []byte(`<Gooey xmlns:nfc="urn:nfc">` + body + `</Gooey>`)
	}
	refused := map[string]string{
		"TextBox":   `<TextBox Text="{{.Label}}"/>`,
		"Checkbox":  `<Checkbox Checked="{{._selected}}" Label="{{.Label}}"/>`,
		"Toggle":    `<Toggle Checked="{{._selected}}" Label="{{.Label}}"/>`,
		"Segmented": `<Segmented Options="a|b" Selected="{{._index}}"/>`,
		"Tabs":      `<Tabs Selected="{{._index}}"><Tab Header="a"><Text>{{.Label}}</Text></Tab></Tabs>`,
		"ItemsView": `<ItemsView Items="{{.Sub}}" Selected="{{._index}}"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>`,
		"into":      `<Button Content="scan" Click="{{nfc:Read ` + "`tag`" + ` | into .Label}}"/>`,
		"nested":    `<VStack><Text>{{.Label}}</Text><HStack><TextBox Text="{{.Label}}"/></HStack></VStack>`,
	}
	for name, inner := range refused {
		t.Run(name, func(t *testing.T) {
			err := Validate(doc(row(inner)), KindPage, ctx())
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "inside an <ItemsView.ItemTemplate>") {
				t.Fatalf("got %v, want a refusal that names the ItemTemplate", err)
			}
		})
	}
	for name, body := range map[string]string{
		"text and button":   row(`<HStack><Text>{{.Label}}</Text><Button Content="x" Click="{{nfc:Read ` + "`tag`" + `}}"/></HStack>`),
		"into in a literal": row(`<Button Content="x" Click="{{nfc:Read ` + "`a | into b`" + `}}"/>`),
		"a nested list":     row(`<ItemsView Items="{{.Sub}}"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>`),
		"inputs outside a row": `<VStack><TextBox Text="{{.Text}}"/><Button Content="scan" Click="{{nfc:Read ` + "`tag`" + ` | into .Text}}"/>` +
			row(`<Text>{{.Label}}</Text>`) + `</VStack>`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := Validate(doc(body), KindPage, ctx()); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
}

// The inputs table names real catalog elements, each with its value
// attribute binding-only, and each entry's bound recognizes the
// element's own component. Validate's row rule reads the attribute and
// actionsOf the component, so a wrong entry would let the two disagree.
func TestInputsMatchTheCatalog(t *testing.T) {
	protos := map[string]gooey.Component{
		"Checkbox": &components.Checkbox{}, "Toggle": &components.Toggle{},
		"Segmented": &components.Segmented{}, "Tabs": &components.Tabs{},
		"TextBox": &components.TextBox{}, "ItemsView": &components.ItemsView{},
	}
	specs := map[string]markup.ElementSpec{}
	for _, e := range markup.BuiltinElements() {
		specs[e.Name] = e
	}
	for _, in := range inputs {
		e, ok := specs[in.element]
		if !ok {
			t.Errorf("%s is not a built-in element", in.element)
			continue
		}
		proto := protos[in.element]
		if got := fmt.Sprintf("%T", proto); got != e.Go {
			t.Errorf("%s builds %s; the test's prototype is %s", in.element, e.Go, got)
		}
		if is, _ := in.bound(proto); !is {
			t.Errorf("%s: bound does not recognize the element's own component %T", in.element, proto)
		}
		var found bool
		for _, a := range e.Attrs {
			if a.Name == in.attr {
				found = true
				if a.Binds != markup.BindsBinding {
					t.Errorf("%s %s is not binding-only, so carrying it does not mean it is bound", in.element, in.attr)
				}
			}
		}
		if !found {
			t.Errorf("%s has no attribute %s", in.element, in.attr)
		}
	}
}

// nfcStub is a handler namespace whose commands do nothing.
type nfcStub struct{}

func (nfcStub) NewCommand(*markup.Call) (gooey.Command, error) { return func() {}, nil }
