package serve

import (
	"image"
	"strings"
	"testing"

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
			if !strings.Contains(err.Error(), "<"+name+">") || !strings.Contains(err.Error(), "no role") {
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
	ok := `<VStack><Text>Title</Text><Text>Body</Text><Image Src="{{.Logo}}" Cols="4" Rows="2"/><ProgressBar Value="{{.Value}}"/>` +
		`<HStack><Button Content="a"/><Button Content="b"/><Button Content="c"/></HStack></VStack>`
	if err := Validate(page(ok), KindNotification, testContext()); err != nil {
		t.Fatalf("a full notification: %v", err)
	}
	bad := map[string]struct{ body, want string }{
		"four buttons": {`<VStack><Text>T</Text><Button Content="1"/><Button Content="2"/><Button Content="3"/><Button Content="4"/></VStack>`, "<Button>"},
		"two bodies":   {`<VStack><Text>T</Text><Text>B</Text><Text>B2</Text></VStack>`, "<Text>"},
		"two images":   {`<VStack><Text>T</Text><Image Src="{{.Logo}}" Cols="4" Rows="2"/><Image Src="{{.Logo}}" Cols="4" Rows="2"/></VStack>`, "<Image>"},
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

func TestValidateMissingValueIsALoadError(t *testing.T) {
	err := Validate(page(`<Text>{{.Nope}}</Text>`), KindPage, &markup.Context{Values: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "not found in context") {
		t.Fatalf("got %v", err)
	}
}

func TestRoleSetV1HasEveryRoleButNone(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range RoleSetV1 {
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
	if RoleSetVersion != 1 {
		t.Fatal("version")
	}
}
