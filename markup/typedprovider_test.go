package markup

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// typedRecorder is a recorder that is a TypedProvider.
type typedRecorder struct{ recorder }

func (*typedRecorder) TypedCalls() {}

const typedURI = "urn:test:typed"

func typedPage(p HandlerProvider, expr string, values map[string]any) (*Context, error) {
	ctx := &Context{Values: values, Dispatcher: gooey.NewDispatcher(),
		Providers: map[string]HandlerProvider{typedURI: p}}
	_, err := Build([]byte(`<Gooey xmlns:t="`+typedURI+`"><Button Content="go" Click="`+expr+`"/></Gooey>`), ctx)
	return ctx, err
}

type rows = []map[string]any

func TestATypedProviderGetsArgumentsAndTargetsOfAnyType(t *testing.T) {
	in, out, errs := prop.NewSource(rows{{"a": 1}}), prop.NewSource[rows](nil), prop.NewSource("")
	r := &typedRecorder{}
	ctx, err := typedPage(r, "{{t:Run .In `x` | into .Out}}", map[string]any{"In": in, "Out": out, "OutError": errs})
	if err != nil {
		t.Fatal(err)
	}
	c := r.calls[0]
	if c.Args[0].Raw != any(in) || c.Args[0].Renders() || c.Args[0].String() != "" || !c.Args[1].Renders() {
		t.Errorf("arguments %+v, want .In's handle, with no text, and a literal", c.Args)
	}
	if !c.Target.Valid() || c.Target.Raw() != any(out) || c.Target.Errors() != errs {
		t.Fatalf("target %+v, want .Out and .OutError", c.Target)
	}
	c.Target.Deliver("text") // for a text target; no other holds it
	c.Target.Post(func() { out.Set(in.Get()) })
	if out.Get() != nil {
		t.Fatal("the target was set before the Dispatcher ran")
	}
	ctx.Dispatcher.Drain()
	if len(out.Get()) != 1 {
		t.Fatalf("the target holds %v, want the row", out.Get())
	}
}

// Any other provider is refused both, as it was before there were typed ones.
func TestOnlyATypedProviderGetsOtherTypes(t *testing.T) {
	values := map[string]any{"In": prop.NewSource[rows](nil), "Out": prop.NewSource[rows](nil),
		"OutError": prop.NewSource(""), "S": prop.NewSource("")}
	for expr, want := range map[string]string{
		"{{t:Run .In | into .S}}":  "a handler argument must be a value a binding can render",
		"{{t:Run .S | into .Out}}": "need *prop.Property[string]",
	} {
		if _, err := typedPage(&recorder{}, expr, values); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", expr, err, want)
		}
		if _, err := typedPage(&typedRecorder{}, expr, values); err != nil {
			t.Errorf("%s for a typed provider: %v", expr, err)
		}
	}
}

// A target that cannot show an error needs a place beside it for one.
func TestATypedTargetNeedsAPlaceForItsError(t *testing.T) {
	for name, values := range map[string]map[string]any{
		"none":         {"M": map[string]any{"Out": prop.NewSource(1)}},
		"not a string": {"M": map[string]any{"Out": prop.NewSource(1), "OutError": prop.NewSource(1)}},
	} {
		_, err := typedPage(&typedRecorder{}, "{{t:Run | into .M.Out}}", values)
		if want := "add a string property M.OutError beside it"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	text := prop.NewSource("")
	r := &typedRecorder{}
	if _, err := typedPage(r, "{{t:Run | into .S}}", map[string]any{"S": text}); err != nil {
		t.Fatal(err)
	}
	if target := r.calls[0].Target; target.Errors() != nil || target.Raw() != any(text) {
		t.Errorf("target %+v, want .S, which shows its own error", target)
	}
}

func rowsOf(comp *gooey.Composer, n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = strings.TrimSpace(render.RowText(comp.Cells(), i))
	}
	return strings.Join(lines, "/")
}

func TestTextOfIsWhatABindingShows(t *testing.T) {
	if s, ok := TextOf(2.50); !ok || s != "2.5" {
		t.Errorf("TextOf(2.50) = %q, %v", s, ok)
	}
	if s, ok := TextOf(rows{}); ok || s != "" {
		t.Errorf("TextOf(rows) = %q, %v; want no text", s, ok)
	}
}

// A page's own records are the rows of a list, with nothing between them.
func TestAnItemsViewShowsARecordsProperty(t *testing.T) {
	p := prop.NewSource(rows{{"n": 1}})
	root, err := Build([]byte(`<Gooey><ItemsView Items="{{.Rows}}"><ItemsView.ItemTemplate><Text>row {{.n}}</Text></ItemsView.ItemTemplate></ItemsView></Gooey>`),
		&Context{Values: map[string]any{"Rows": p}})
	if err != nil {
		t.Fatal(err)
	}
	comp := gooey.NewComposer(root, 20, 3)
	comp.Frame()
	p.Set(rows{{"n": 2}, {"n": 3}})
	comp.Frame()
	if got := rowsOf(comp, 2); got != "row 2/row 3" {
		t.Fatalf("the list shows %q, want its new rows", got)
	}
}
