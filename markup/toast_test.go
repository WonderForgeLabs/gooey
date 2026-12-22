package markup

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
)

// The markup side of actionable toasts (#624): a <ToastHost.ToastTemplate>
// built once per toast against that toast's values, its commands
// dismissing the toast, and the placement attributes.

const toastMarkupPage = `<Gooey>
  <Canvas>
    <Text>{{.Banner}}</Text>
    <ToastHost Name="toasts" Corner="BottomLeft" Inset="1,0,0,1" Stack="Up" MaxVisible="2">
      <ToastHost.ToastTemplate>
        <HStack Gap="1">
          <Text>{{.Text}}</Text>
          <Button Name="undo" Content="Undo" Click="{{.Undo}}"/>
          <Button Content="Keep" Click="OnKeep"/>
          <Button Content="x" Click="{{._dismiss}}"/>
        </HStack>
      </ToastHost.ToastTemplate>
    </ToastHost>
  </Canvas>
</Gooey>`

func toastMarkupCtx(kept *int) *Context {
	return &Context{
		Values:   map[string]any{"Banner": "page"},
		Handlers: map[string]gooey.Action{"OnKeep": gooey.Command(func() { *kept++ })},
	}
}

// The acceptance test the issue names: a page with a ToastTemplate whose
// Button is bound to a command passed through ShowWith; show a toast,
// click the button through DispatchMouse, see the command run and the
// toast dismissed.
func TestAToastTemplateButtonRunsItsCommandAndDismissesTheToast(t *testing.T) {
	kept := 0
	ctx := toastMarkupCtx(&kept)
	w, err := Build([]byte(toastMarkupPage), ctx)
	if err != nil {
		t.Fatal(err)
	}
	host, err := Find[*components.ToastHost](ctx, "toasts")
	if err != nil {
		t.Fatal(err)
	}
	c := gooey.NewComposer(w, 40, 6)
	c.Frame()

	undone := 0
	host.ShowWith(map[string]any{"Text": "deleted", "Undo": gooey.Command(func() { undone++ })})
	c.Frame()
	// BottomLeft, inset one column from the left and one row from the
	// bottom: the toast sits on row 4 starting at column 1.
	if got := cellRow(c.Cells(), 4); !strings.HasPrefix(got, " deleted [ Undo ] [ Keep ] [ x ]") {
		t.Fatalf("row 4 = %q, want the templated toast inset at the bottom-left", got)
	}

	x := strings.Index(cellRow(c.Cells(), 4), "Undo")
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: x, Y: 4})
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: x, Y: 4})
	c.Frame()
	if undone != 1 {
		t.Fatalf("clicking Undo ran its command %d times, want 1", undone)
	}
	if got := cellRow(c.Cells(), 4); strings.Contains(got, "deleted") {
		t.Fatalf("row 4 = %q after the click; the toast should be gone", got)
	}

	// A code-behind handler is a command inside the toast too, and the
	// toast's own dismiss value works from markup. Every toast supplies
	// Undo: a template binding a value the toast lacks fails the toast,
	// the way a row binding a missing item key fails the row.
	host.ShowWith(map[string]any{"Text": "one", "Undo": gooey.Command(func() {})})
	c.Frame()
	x = strings.Index(cellRow(c.Cells(), 4), "Keep")
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: x, Y: 4})
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: x, Y: 4})
	c.Frame()
	if kept != 1 || strings.Contains(cellRow(c.Cells(), 4), "one") {
		t.Fatalf("the code-behind handler ran %d times and row 4 = %q; want once and the toast gone", kept, cellRow(c.Cells(), 4))
	}
	host.ShowWith(map[string]any{"Text": "two", "Undo": gooey.Command(func() {})})
	c.Frame()
	x = strings.Index(cellRow(c.Cells(), 4), "[ x ]") + 2
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: x, Y: 4})
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: x, Y: 4})
	c.Frame()
	if strings.Contains(cellRow(c.Cells(), 4), "two") {
		t.Fatalf("{{._dismiss}} left the toast up: row 4 = %q", cellRow(c.Cells(), 4))
	}
}

// The attributes reach the host.
func TestToastHostAttributesReachTheHost(t *testing.T) {
	kept := 0
	ctx := toastMarkupCtx(&kept)
	if _, err := Build([]byte(toastMarkupPage), ctx); err != nil {
		t.Fatal(err)
	}
	host, _ := Find[*components.ToastHost](ctx, "toasts")
	if host.Corner != components.ToastBottomLeft || host.Stack != components.ToastStackUp ||
		host.MaxVisible != 2 || host.Inset != (gooey.Thickness{L: 1, T: 0, R: 0, B: 1}) {
		t.Fatalf("host = corner %v stack %v max %d inset %+v", host.Corner, host.Stack, host.MaxVisible, host.Inset)
	}
	if host.Template == nil {
		t.Fatal("a <ToastHost.ToastTemplate> did not set the host's Template")
	}
}

// Dot is the toast's values. The page's values are out of reach, so a
// template naming one fails at Show, as the toast's Err, not by quietly
// reading the page.
func TestAToastTemplateCannotReachThePagesValues(t *testing.T) {
	page := `<Gooey><ToastHost Name="toasts">
	  <ToastHost.ToastTemplate><Text>{{.Banner}}</Text></ToastHost.ToastTemplate>
	</ToastHost></Gooey>`
	kept := 0
	ctx := toastMarkupCtx(&kept)
	if _, err := Build([]byte(page), ctx); err != nil {
		t.Fatal(err)
	}
	host, _ := Find[*components.ToastHost](ctx, "toasts")
	toast := host.Show("x")
	if toast.Err() == nil || !strings.Contains(toast.Err().Error(), "Banner") {
		t.Fatalf("Err() = %v, want a failure naming the page value the template cannot see", toast.Err())
	}
}

func TestToastHostRefusesMalformedMarkup(t *testing.T) {
	for _, tc := range []struct{ name, page, want string }{
		{"two template children", `<Gooey><ToastHost><ToastHost.ToastTemplate><Text>a</Text><Text>b</Text></ToastHost.ToastTemplate></ToastHost></Gooey>`,
			"exactly one child"},
		{"an empty template", `<Gooey><ToastHost><ToastHost.ToastTemplate></ToastHost.ToastTemplate></ToastHost></Gooey>`,
			"exactly one child"},
		{"an unknown corner", `<Gooey><ToastHost Corner="Middle"/></Gooey>`, "unknown corner"},
		{"an unknown stack", `<Gooey><ToastHost Stack="Sideways"/></Gooey>`, "unknown stack order"},
		{"a negative cap", `<Gooey><ToastHost MaxVisible="-1"/></Gooey>`, "cannot be negative"},
		{"a visual child", `<Gooey><ToastHost><Text>a</Text></ToastHost></Gooey>`, "takes no children"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Build([]byte(tc.page), &Context{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// esc follows the KeyBinding pattern: the host claims no key, and a
// template opts in with a binding scoped to the toast. Bound to
// {{._unfocus}}, esc gives focus back and leaves the toast up. Through
// markup, every command in a toast is wrapped to dismiss it after it
// runs; _unfocus is the one that must not be.
func TestEscBoundToUnfocusInATemplateGivesFocusBackAndKeepsTheToast(t *testing.T) {
	page := `<Gooey><Canvas>
	  <Button Name="edit" Content="Edit"/>
	  <ToastHost Name="toasts">
	    <ToastHost.ToastTemplate>
	      <HStack Gap="1">
	        <KeyBinding Gesture="esc" Command="{{._unfocus}}"/>
	        <Text>{{.Text}}</Text>
	        <Button Content="x" Click="{{._dismiss}}"/>
	      </HStack>
	    </ToastHost.ToastTemplate>
	  </ToastHost>
	</Canvas></Gooey>`
	ctx := &Context{}
	w, err := Build([]byte(page), ctx)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := Find[*components.ToastHost](ctx, "toasts")
	edit, _ := Find[*components.Button](ctx, "edit")
	c := gooey.NewComposer(w, 40, 5)
	c.Frame()
	c.Focus().SetFocus(edit)
	host.Show("saved")
	c.Frame()
	if !host.FocusNewest() {
		t.Fatal("FocusNewest found no focus stop in the toast")
	}
	if c.Focus().Focused() == gooey.Component(edit) {
		t.Fatal("FocusNewest left focus on Edit")
	}
	if !c.HandleKey(input.Named(input.KeyEsc)) {
		t.Fatal("esc inside the toast was not consumed by the template's binding")
	}
	c.Frame()
	if c.Focus().Focused() != gooey.Component(edit) {
		t.Fatalf("esc gave focus to %T, want the Edit button it came from", c.Focus().Focused())
	}
	if !strings.Contains(cellRow(c.Cells(), 0), "saved") {
		t.Fatalf("row 0 = %q; esc bound to _unfocus dismissed the toast", cellRow(c.Cells(), 0))
	}
}

// Only an element the user INVOKES dismisses its toast (review of #627).
// A TextBox's Changed fires on every keystroke and a Timer's Tick on its
// own; if they dismissed the toast, a reply box would close on its first
// character and a countdown on its first tick.
func TestATextBoxChangedOrTimerTickInAToastLeavesItUp(t *testing.T) {
	page := `<Gooey><Canvas>
	  <ToastHost Name="toasts">
	    <ToastHost.ToastTemplate>
	      <HStack Gap="1">
	        <TextBox Text="{{.Reply}}" Changed="{{.Typed}}"/>
	        <Timer Interval="1s" Tick="{{.Ticked}}"/>
	        <Button Content="Send" Click="{{.Send}}"/>
	      </HStack>
	    </ToastHost.ToastTemplate>
	  </ToastHost>
	</Canvas></Gooey>`
	ctx := &Context{}
	w, err := Build([]byte(page), ctx)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := Find[*components.ToastHost](ctx, "toasts")
	c := gooey.NewComposer(w, 40, 5)
	c.Frame()
	var typed, ticked, sent int
	shown := host.ShowWith(map[string]any{
		"Reply":  prop.NewSource(""),
		"Typed":  func() { typed++ },
		"Ticked": func() { ticked++ },
		"Send":   func() { sent++ },
	})
	if shown.Err() != nil {
		t.Fatal(shown.Err())
	}
	c.Frame()
	var box *components.TextBox
	var timer *components.Timer
	var send *components.Button
	var walk func(gooey.Component)
	walk = func(n gooey.Component) {
		switch v := n.(type) {
		case *components.TextBox:
			box = v
		case *components.Timer:
			timer = v
		case *components.Button:
			send = v
		}
		if p, ok := n.(gooey.Container); ok {
			for _, k := range p.ChildComponents() {
				walk(k)
			}
		}
		// A Timer is non-visual, so markup attaches it to its panel
		// rather than adding it as a child.
		if a, ok := n.(gooey.Attacher); ok {
			for _, k := range a.Attachments() {
				walk(k)
			}
		}
	}
	walk(host)
	if box == nil || timer == nil || send == nil {
		t.Fatalf("template built TextBox=%v Timer=%v Button=%v", box != nil, timer != nil, send != nil)
	}
	box.Changed.Run()
	timer.Tick.Run()
	if typed != 1 || ticked != 1 {
		t.Fatalf("Changed ran %d times and Tick %d; want 1 each", typed, ticked)
	}
	if len(host.ChildComponents()) != 1 {
		t.Fatalf("a Changed or a Tick dismissed the toast: %d left", len(host.ChildComponents()))
	}
	send.Click.Run()
	if sent != 1 || len(host.ChildComponents()) != 0 {
		t.Fatalf("Send ran %d times and left %d toasts; a Click must run and dismiss", sent, len(host.ChildComponents()))
	}
}
