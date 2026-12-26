package serve

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

const reshaped = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:serve="wonderforge.io/gooey/serve">
  <!-- <Text Name="Title">not this one</Text> -->
  <VStack>
    <Text Name="Title">{{.Title}}</Text>
    <TextBox Name="Who" Text="{{.Who}}"/>
    <Grid Cols="*,Auto">
      <Text Name="Left" Grid.Col="0">left</Text>
      <Button Name="Go" Grid.Col="1" Visibility="{{.Shown}}" Content="Go" Click="{{serve:Command ` + "`go` .Who" + `}}"/>
    </Grid>
    <ItemsView Name="Rows" Items="{{.Rows}}" Key="ID">
      <ItemsView.ItemTemplate><Border Title="{{.ID}}"><Text Name="Row">{{.Text}}</Text></Border></ItemsView.ItemTemplate>
    </ItemsView>
  </VStack>
</Gooey>`

func fragment(inner string) []byte {
	return []byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:serve="wonderforge.io/gooey/serve">` + inner + `</Gooey>`)
}

func openReshaped(t *testing.T, caps ...string) (*Session, *[]string) {
	t.Helper()
	var ran []string
	s, err := Open(Surface{ID: "s", Kind: KindPage, Markup: []byte(reshaped), Values: map[string]any{
		"Title": "Hello", "Who": "", "Shown": true, "Rows": []map[string]any{{"ID": "a", "Text": "one"}, {"ID": "b", "Text": "two"}},
	}}, Hello{RoleSetVersion: RoleSetVersion, Capabilities: caps}, Config{OnCommand: func(_, name string, args []string) error {
		ran = append(ran, name+" "+strings.Join(args, ","))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, &ran
}

// named is every node whose id ends in the Name given to it.
func named(n *Node, name string) []*Node {
	var out []*Node
	if strings.HasSuffix(n.ID, "n:"+name) {
		out = append(out, n)
	}
	for _, c := range n.Children {
		out = append(out, named(c, name)...)
	}
	return out
}

// texts is the text of every text node under n.
func texts(n *Node) []string {
	var out []string
	if n.Role == gooey.RoleText {
		out = append(out, n.Name)
	}
	for _, c := range n.Children {
		out = append(out, texts(c)...)
	}
	return out
}

func one(t *testing.T, s *Session, name string) *Node {
	t.Helper()
	n, _ := s.Snapshot()
	at := named(n, name)
	if len(at) != 1 {
		t.Fatalf("%d nodes are named %q", len(at), name)
	}
	return at[0]
}

// follows checks that res takes a client's tree to the one the session has.
func follows(t *testing.T, s *Session, before *Node, from int64, res Result) {
	t.Helper()
	now, rev := s.Snapshot()
	if res.Revision != from+1 || rev != res.Revision {
		t.Fatalf("the revision went from %d to %d, and the session says %d", from, res.Revision, rev)
	}
	got, err := Apply(before, res.Ops)
	if err != nil {
		t.Fatal(err)
	}
	if left := Diff(got, now); len(left) > 0 {
		t.Fatalf("the ops leave %d more to do: %+v", len(left), left)
	}
}

func TestSwapMarkupKeepsTheValues(t *testing.T) {
	s, ran := openReshaped(t)
	name := "Ada"
	if _, err := s.Apply(Act{SurfaceID: "s", NodeID: one(t, s, "Who").ID, SetValue: &name}); err != nil {
		t.Fatal(err)
	}
	before, from := s.Snapshot()
	next := fragment(`<VStack><Button Name="Greet" Content="{{.Title}}" Click="{{serve:Command ` + "`greet` .Who" + `}}"/></VStack>`)
	res, err := s.SwapMarkup(next)
	if err != nil {
		t.Fatal(err)
	}
	follows(t, s, before, from, res)
	if string(s.Markup()) != string(next) {
		t.Error("Markup is not what was swapped in")
	}
	greet := one(t, s, "Greet")
	if _, err := s.Apply(Act{SurfaceID: "s", NodeID: greet.ID, Invoke: "Click"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*ran, []string{"greet Ada"}) {
		t.Errorf("the new button ran %q", *ran)
	}
	// The host goes on setting the values, those too that nothing binds now.
	if _, err := s.SetValues(map[string]any{"Title": "Goodbye", "Shown": false}); err != nil {
		t.Fatal(err)
	}
	if got := one(t, s, "Greet").Name; got != "Goodbye" {
		t.Errorf("a value set after the swap shows %q", got)
	}
	if v := s.Values(); v["Who"] != "Ada" || v["Shown"] != false {
		t.Errorf("the values are %v", v)
	}
}

func TestPatchMarkupChangesOneElement(t *testing.T) {
	s, _ := openReshaped(t)
	before, from := s.Snapshot()
	res, err := s.PatchMarkup("Title", fragment(`<Text Name="Title" Style="warn">Look: {{.Title}}</Text>`))
	if err != nil {
		t.Fatal(err)
	}
	follows(t, s, before, from, res)
	if n := one(t, s, "Title"); n.Name != "Look: Hello" || n.Style != "warn" {
		t.Errorf("the title is %+v", n)
	}
	if !strings.Contains(string(s.Markup()), "not this one") {
		t.Error("the comment was patched, or lost")
	}

	// In a row's template, and an element that closes itself.
	if _, err := s.PatchMarkup("Row", fragment(`<Text Name="Row">{{.Text}}!</Text>`)); err != nil {
		t.Fatal(err)
	}
	if got := texts(one(t, s, "Rows")); !slices.Equal(got, []string{"one!", "two!"}) {
		t.Errorf("the rows are %q", got)
	}
	if _, err := s.PatchMarkup("Who", fragment(`<Text Name="Who">{{.Who}}</Text>`)); err != nil {
		t.Fatal(err)
	}

	// What it does not say of its place stays, and what it says is its own.
	if _, err := s.PatchMarkup("Go", fragment(`<Button Name="Go" Content="Went"/>`)); err != nil {
		t.Fatal(err)
	}
	if src := string(s.Markup()); !strings.Contains(src, `<Button Grid.Col="1" Visibility="{{.Shown}}" Name="Go" Content="Went"/>`) {
		t.Errorf("the patched button lost its place: %s", src)
	}
	// An empty attribute is stated too: it is refused as what it is, not as
	// one that is there twice.
	if _, err := s.PatchMarkup("Go", fragment(`<Button Name="Go" Grid.Col="" Content="Went"/>`)); err == nil || !strings.Contains(err.Error(), "Grid.Col") {
		t.Errorf("an empty Grid.Col gave %v", err)
	}
	if _, err := s.PatchMarkup("Go", fragment(`<Button Name="Go" Grid.Col="0" Visibility="Hidden" Content="Went"/>`)); err != nil {
		t.Fatal(err)
	}
	if src := string(s.Markup()); strings.Count(src, "Visibility") != 1 || strings.Contains(src, `Grid.Col="1"`) {
		t.Errorf("the patch's own layout is not all there is: %s", src)
	}
}

func TestAPatchMayHaveAPrefix(t *testing.T) {
	page := `<g:Gooey xmlns:g="wonderforge.io/gooey/2026"><g:Grid Cols="*,*"><g:Text Name="A" Grid.Col="1">a</g:Text></g:Grid></g:Gooey>`
	got, err := patch([]byte(page), "A", []byte(`<g:Gooey xmlns:g="wonderforge.io/gooey/2026"><g:Text Name="A">b</g:Text></g:Gooey>`))
	if want := strings.Replace(page, `Name="A" Grid.Col="1">a<`, `Grid.Col="1" Name="A">b<`, 1); err != nil || string(got) != want {
		t.Errorf("the page is %s, %v", got, err)
	}
}

func TestRefusedMarkupChangesNothing(t *testing.T) {
	s, _ := openReshaped(t, "clipboard")
	before, from := s.Snapshot()
	swap := func(inner string) func() error {
		return func() error {
			_, err := s.SwapMarkup(fragment(inner))
			if verr := s.ValidateMarkup(fragment(inner)); (verr == nil) != (err == nil) {
				t.Errorf("ValidateMarkup says %v, and SwapMarkup %v", verr, err)
			}
			return err
		}
	}
	patch := func(name, inner string) func() error {
		return func() error { _, err := s.PatchMarkup(name, fragment(inner)); return err }
	}
	for _, c := range []struct {
		what, want string
		do         func() error
	}{
		{"no XML", "", swap(`<VStack>`)},
		{"an element of a terminal", "Canvas", swap(`<Canvas/>`)},
		{"a value it does not have", "Secret", swap(`<Text>{{.Secret}}</Text>`)},
		{"a name twice", "Name", swap(`<VStack><Text Name="A">a</Text><Text Name="A">b</Text></VStack>`)},
		{"a namespace of the process", "xmlns:x", func() error {
			_, err := s.SwapMarkup([]byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/shell"><Text>a</Text></Gooey>`))
			return err
		}},
		{"a capability the client does not have", "camera", func() error {
			_, err := s.SwapMarkup([]byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:c="wonderforge.io/gooey/cap/camera"><Text>a</Text></Gooey>`))
			return err
		}},
		{"no such element", `"Nobody"`, patch("Nobody", `<Text Name="Nobody">a</Text>`)},
		{"no name", "needs the Name", patch("", `<Text>a</Text>`)},
		{"another name", `"Other"`, patch("Title", `<Text Name="Other">a</Text>`)},
		{"two elements", "more", patch("Title", `<Text Name="Title">a</Text><Text>b</Text>`)},
		{"nothing", "one child", patch("Title", ``)},
		{"a name another element has", "Who", patch("Title", `<VStack Name="Title"><Text Name="Who">a</Text></VStack>`)},
		{"a namespace the page lacks", "xmlns:c", func() error {
			_, err := s.PatchMarkup("Title", []byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:c="wonderforge.io/gooey/cap/clipboard"><Text Name="Title">a</Text></Gooey>`))
			return err
		}},
	} {
		if err := c.do(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: the error is %v", c.what, err)
		}
	}
	if err := s.ValidateMarkup([]byte(reshaped)); err != nil {
		t.Errorf("the page's own markup: %v", err)
	}
	now, rev := s.Snapshot()
	if len(Diff(before, now)) > 0 || rev != from || string(s.Markup()) != reshaped {
		t.Error("the page changed")
	}
}

func TestASwapDropsTheRequestsThatWait(t *testing.T) {
	src := func(name string) []byte {
		return []byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:c="wonderforge.io/gooey/cap/clipboard"><VStack><Button Name="` + name + `" Content="{{.Text}}" Click="{{c:Read | into .Text}}"/></VStack></Gooey>`)
	}
	s, err := Open(Surface{ID: "s", Kind: KindPage, Markup: src("A"), Values: map[string]any{"Text": "none"}},
		Hello{RoleSetVersion: RoleSetVersion, Capabilities: []string{"clipboard"}}, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	res, err := s.Apply(Act{SurfaceID: "s", NodeID: one(t, s, "A").ID, Invoke: "Click"})
	if err != nil || len(res.Requests) != 1 {
		t.Fatalf("the click made %+v, %v", res, err)
	}
	if _, err := s.SwapMarkup(src("B")); err != nil {
		t.Fatal(err)
	}
	if p := s.Pending(); len(p) > 0 {
		t.Errorf("these still wait: %+v", p)
	}
	_, err = s.Apply(Act{SurfaceID: "s", CapabilityResult: &CapabilityResult{RequestID: res.Requests[0].RequestID, Value: "late"}})
	if !errors.Is(err, ErrUnknownRequest) || s.Values()["Text"] != "none" {
		t.Errorf("the late answer gave %v and %v", err, s.Values())
	}
}

func TestAClosedSessionTakesNoMarkup(t *testing.T) {
	s, _ := openReshaped(t)
	s.Close()
	if _, err := s.SwapMarkup([]byte(reshaped)); !errors.Is(err, ErrClosed) {
		t.Errorf("SwapMarkup: %v", err)
	}
	if err := s.ValidateMarkup([]byte(reshaped)); !errors.Is(err, ErrClosed) {
		t.Errorf("ValidateMarkup: %v", err)
	}
	if s.Markup() != nil {
		t.Error("Markup is there")
	}
}
