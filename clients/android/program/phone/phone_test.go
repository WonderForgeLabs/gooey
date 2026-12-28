package phone

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/serve"
)

func TestAddress(t *testing.T) {
	for typed, want := range map[string]string{
		" gooey.example ":                 "https://gooey.example/",
		"Gooey.Example/status/":           "https://gooey.example/status/",
		"https://gooey.example:8443/a":    "https://gooey.example:8443/a",
		"HTTPS://gooey.example":           "https://gooey.example/",
		"http://192.168.1.20:8080":        "http://192.168.1.20:8080/",
		"http://100.101.102.103/":         "http://100.101.102.103/",
		"http://[fd00::1]:8080/":          "http://[fd00::1]:8080/",
		"http://printer.local/x?y=1":      "http://printer.local/x?y=1",
		"http://192.168.1.20:80":          "http://192.168.1.20/",
		"https://gooey.example:443/":      "https://gooey.example/",
		"https://nas:80/":                 "https://nas:80/",
		"http://[fd00:0::0001]:80/":       "http://[fd00::1]/",
		"http://nas:080/":                 "http://nas/",
		"http://192.168.1.20:08080/":      "http://192.168.1.20:8080/",
		"http://nas:99999/":               "",
		"http://[::ffff:192.168.1.20]/":   "http://192.168.1.20/",
		"http://192.168.1.20./":           "http://192.168.1.20/",
		"https://nas.0b1/":                "https://nas.0b1/",
		"http://3232235796/":              "",
		"http://0xc0a80114/":              "",
		"http://192.168.276/":             "",
		"http://[fe80::1%25eth0]/":        "",
		"http://nas":                      "http://nas/",
		"":                                "",
		"https://":                        "",
		"two words":                       "",
		"http://gooey.example/":           "",
		"http://8.8.8.8/":                 "",
		"http://notlocal.example.com/":    "",
		"https://me:secret@gooey.example": "",
		"javascript://gooey.example/x":    "",
		"file:///etc/hosts":               "",
	} {
		got, err := Address(typed)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Address(%q) = %q, %v; want %q", typed, got, err, want)
		}
	}
}

type fake struct {
	servers string
	files   []File
	did     []string
}

func (f *fake) Servers() string        { return f.servers }
func (f *fake) SaveServers(s string)   { f.servers = s }
func (f *fake) Files() []File          { return f.files }
func (f *fake) PickFile()              { f.did = append(f.did, "pick") }
func (f *fake) OpenFile(id string)     { f.did = append(f.did, "file "+id) }
func (f *fake) OpenServer(a, n string) { f.did = append(f.did, "server "+a+" "+n) }
func (f *fake) RemoveFile(id string) {
	f.files = slices.DeleteFunc(f.files, func(x File) bool { return x.ID == id })
}

// page is an open surface, and what a client does with one.
type page struct {
	t    *testing.T
	id   string
	sess *serve.Session
}

func show(t *testing.T, s serve.Surface, cfg serve.Config) page {
	t.Helper()
	sess, err := serve.Open(s, serve.Hello{RoleSetVersion: serve.RoleSetVersion}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Close)
	return page{t, s.ID, sess}
}

func home(t *testing.T, f *fake) page {
	t.Helper()
	var p page
	h, err := NewHome(f, func(v map[string]any) error { _, err := p.sess.SetValues(v); return err })
	if err != nil {
		t.Fatal(err)
	}
	s, cfg := h.Surface()
	p = show(t, s, cfg)
	return p
}

// text is every text of the page, one to a line.
func (p page) text() string {
	n, _ := p.sess.Snapshot()
	var out []string
	var walk func(*serve.Node)
	walk = func(n *serve.Node) {
		if n.Role == gooey.RoleText {
			out = append(out, n.Name)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(out, "\n")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (p page) act(a serve.Act) {
	p.t.Helper()
	a.SurfaceID = p.id
	if _, err := p.sess.Apply(a); err != nil {
		p.t.Fatal(err)
	}
}

// node is the id of the one node whose id ends in end.
func (p page) node(end string) string {
	p.t.Helper()
	var ids, all []string
	n, _ := p.sess.Snapshot()
	var walk func(*serve.Node)
	walk = func(n *serve.Node) {
		all = append(all, n.ID)
		if strings.HasSuffix(n.ID, end) {
			ids = append(ids, n.ID)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(n)
	if len(ids) != 1 {
		p.t.Fatalf("%d nodes end in %q: %q", len(ids), end, all)
	}
	return ids[0]
}

func (p page) press(end string) { p.t.Helper(); p.act(serve.Act{NodeID: p.node(end), Invoke: "Click"}) }
func (p page) enter(end, value string) {
	p.t.Helper()
	p.act(serve.Act{NodeID: p.node(end), SetValue: &value})
}

func TestSeveralServersAreAddedOpenedAndRemoved(t *testing.T) {
	f := &fake{}
	p := home(t, f)
	fault := func(want bool) {
		t.Helper()
		if n, _ := p.sess.Snapshot(); strings.Contains(mustJSON(t, n), "fault") != want {
			t.Errorf("the page shows a fault: %v, want %v", !want, want)
		}
	}
	fault(false)
	if !strings.Contains(p.text(), "None yet. Add the address") {
		t.Fatalf("an empty list says nothing:\n%s", p.text())
	}

	p.enter("n:Address", "http://gooey.example")
	p.press("n:Add")
	if f.servers != "" || !strings.Contains(p.text(), "needs https") {
		t.Fatalf("a refused address: saved %q\n%s", f.servers, p.text())
	}

	fault(true)

	p.enter("n:Address", "gooey.example/status")
	p.press("n:Add")
	fault(false)
	p.enter("n:Address", "http://192.168.1.20:8080")
	p.enter("n:ServerName", "Workshop")
	p.press("n:Add")
	if got := p.text(); !strings.Contains(got, "gooey.example/status") || !strings.Contains(got, "Workshop") || strings.Contains(got, "needs https") {
		t.Fatalf("two servers:\n%s", got)
	}

	// A new start of the app has what was saved.
	p = home(t, f)
	p.press("192.168.1.20:8080%2F/0/2/0")
	p.press("status/0/2/1")
	if want := []string{"server http://192.168.1.20:8080/ Workshop"}; !slices.Equal(f.did, want) {
		t.Errorf("did %q, want %q", f.did, want)
	}
	if strings.Contains(f.servers, "gooey.example") || !strings.Contains(f.servers, "Workshop") {
		t.Errorf("after the removal: %s", f.servers)
	}
}

func TestAServerAddedTwiceIsOneWithTheNewName(t *testing.T) {
	f := &fake{}
	p := home(t, f)
	for _, name := range []string{"Old", "New"} {
		p.enter("n:Address", "gooey.example")
		p.enter("n:ServerName", name)
		p.press("n:Add")
	}
	if want := `[{"address":"https://gooey.example/","name":"New"}]`; f.servers != want {
		t.Errorf("saved %s, want %s", f.servers, want)
	}
}

func TestFilesAreListedOpenedAndRemoved(t *testing.T) {
	f := &fake{files: []File{{"a", "hello.gooey"}, {"b", "order.gooey"}}}
	p := home(t, f)
	p.press("n:Pick")
	p.press("k:a/0/1/0")
	p.press("k:b/0/1/1")
	if want := []string{"pick", "file a"}; !slices.Equal(f.did, want) {
		t.Errorf("did %q, want %q", f.did, want)
	}
	if got := p.text(); !strings.Contains(got, "hello.gooey") || strings.Contains(got, "order.gooey") {
		t.Errorf("after the removal:\n%s", got)
	}
}

func TestAFileRunsOnItsOwnProperties(t *testing.T) {
	p := show(t, FilePage([]byte(`<!-- a page -->
<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x = 'wonderforge.io/gooey/x' xmlns:also="wonderforge.io/gooey/x">
  <x:Property Name="Who" Type="string" Default="world"/>
  <x:Property Name="Rush" Type="bool"></x:Property>
  <also:Property Name="Size" Type="int" Default="1"/>
  <VStack>
    <Text xmlns:x="wonderforge.io/gooey/x">Hello {{.Who}}</Text>
    <TextBox Name="Who" Text="{{.Who}}"/>
    <Checkbox Name="Rush" Label="Rush" Checked="{{.Rush}}"/>
    <Segmented Name="Size" Options="S|M|L" Selected="{{.Size}}"/>
  </VStack>
</Gooey>`)), serve.Config{})
	if got := p.text(); got != "Hello world" {
		t.Fatalf("it opens with %q", got)
	}
	p.enter("n:Who", "Ada")
	if got := p.text(); got != "Hello Ada" {
		t.Errorf("after typing: %q", got)
	}
}

func TestAFileThatCannotRunSaysWhy(t *testing.T) {
	for name, c := range map[string]struct{ src, says string }{
		"not markup": {"hello", "This file cannot run here."},
		"empty":      {"", "This file cannot run here."},
		"terminal":   {`<Gooey xmlns="wonderforge.io/gooey/2026"><Canvas/></Gooey>`, "<Canvas>"},
		"namespace":  {`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:exec="gooey.dev/handlers/exec"><Text>x</Text></Gooey>`, "xmlns:exec"},
		"a command":  {`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:serve="wonderforge.io/gooey/serve"><Button Content="x" Click="{{serve:Command ` + "`x`" + `}}"/></Gooey>`, "serve:Command"},
		"a type":     {`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x"><x:Property Name="C" Type="color"/><Text>x</Text></Gooey>`, "C is of the type color"},
	} {
		if got := show(t, FilePage([]byte(c.src)), FileConfig()).text(); !strings.Contains(got, c.says) {
			t.Errorf("%s: %q does not say %q", name, got, c.says)
		}
	}
}

// The runner's own sample also reads a file beside it (fs:Read), which the
// app grants to nobody's file.
func TestAFileThatReadsFilesIsRefused(t *testing.T) {
	src, err := os.ReadFile("../../../../hosts/player/samples/hello.gooey")
	if err != nil {
		t.Fatal(err)
	}
	if got := show(t, FilePage(src), FileConfig()).text(); !strings.Contains(got, "handlers/fs") {
		t.Errorf("a file that reads files says %q", got)
	}
}

func TestAFileComputesWhatItShows(t *testing.T) {
	p := show(t, FilePage([]byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x"
    xmlns:str="gooey.dev/handlers/str" xmlns:sets="gooey.dev/handlers/sets">
  <x:Property Name="Who" Type="string" Default="ada"/>
  <VStack>
    <Text>{{str:Upper .Who}}</Text>
    <TextBox Name="Who" Text="{{.Who}}"/>
  </VStack>
</Gooey>`)), FileConfig())
	p.enter("n:Who", "bo")
	if got := p.text(); got != "BO" {
		t.Errorf("after typing: %q", got)
	}
}

func TestAFileCannotAskForAllTheMemory(t *testing.T) {
	const head = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x" xmlns:str="gooey.dev/handlers/str">`
	pad := show(t, FilePage([]byte(head+"<Text>{{str:Pad `a` `4000000000`}}</Text></Gooey>")), FileConfig())
	if got := pad.text(); !strings.Contains(got, "cannot run here") || !strings.Contains(got, "Pad width") {
		t.Errorf("a Pad of 4 GB says %q", got)
	}
	many := strings.Repeat("a", 1<<17)
	for _, call := range []string{"Replace .A `a` .A", "Join `, `" + strings.Repeat(" .A", 9)} {
		p := show(t, FilePage([]byte(head+`<x:Property Name="A" Type="string" Default="`+many+`"/>`+
			"<Text>{{str:"+call+"}}</Text></Gooey>")), FileConfig())
		if got := p.text(); !strings.HasPrefix(got, "ERROR: str:") {
			t.Errorf("%.12s says %.80q", call, got)
		}
	}
}
