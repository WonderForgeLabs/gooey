package main_test

import (
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/graphics"
	"github.com/WonderForgeLabs/gooey/handlers/net/netcore"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	"github.com/WonderForgeLabs/gooey/hosts/packs/stocks/stockscore"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// native is the player's view of the page's two packs without the
// WebAssembly: stocks answered by packrt and net by its own client, both in
// this process.
type native struct {
	mu    sync.Mutex
	calls []packs.Finished
	last  uint64
}

const netID, stocksID = "gooey.dev/packs/net", "gooey.dev/packs/stocks"

func (*native) Load(id, source, digest string) ([]packs.Function, error) {
	switch id {
	case netID:
		return []packs.Function{{Name: netcore.NameGet, Positions: packs.EventPosition}}, nil
	case stocksID:
	default:
		return nil, &packs.LoadError{Kind: packs.LoadInvalid, Message: "the page declares " + id}
	}
	var out []packs.Function
	for _, f := range packrt.Describe() {
		var p packs.Position
		if f.Value {
			p |= packs.ValuePosition
		}
		if f.Event {
			p |= packs.EventPosition
		}
		g := packs.Function{Name: f.Name, Positions: p}
		if f.Types != nil {
			g.Types = &packs.Types{Returns: packs.Kind(f.Types.Returns)}
		}
		out = append(out, g)
	}
	return out, nil
}

func (*native) Check(id, fn string, args []packs.Shape) error {
	if id == netID {
		return netcore.Check(fn, make([]pure.Arg, len(args)))
	}
	in := make([]packrt.Shape, len(args))
	for i, a := range args {
		in[i] = packrt.Shape(a)
	}
	if err := packrt.Check(fn, in); err != nil {
		return &packs.Failure{Kind: packs.FailPack, Message: err.Message}
	}
	return nil
}

func (*native) Call(id, fn string, args []packs.Value) (packs.Value, error) {
	if id == netID {
		c := netcore.Client{HTTP: http.DefaultClient, MaxBody: netcore.DefaultMaxBody}
		return packs.Value{Kind: packs.KindText, Text: c.Get(args[0].Text)}, nil
	}
	in := make([]packrt.Value, len(args))
	for i, a := range args {
		in[i] = packrt.Value{Kind: packrt.Kind(a.Kind), Text: a.Text}
	}
	v, err := packrt.Call(fn, in)
	if err != nil {
		return packs.Value{}, &packs.Failure{Kind: packs.FailPack, Message: err.Message}
	}
	return packs.Value{Kind: packs.Kind(v.Kind), Text: v.Text}, nil
}

func (n *native) Start(id, fn string, args []packs.Value) (uint64, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.last++
	call := n.last
	go func() {
		v, err := n.Call(id, fn, args)
		n.mu.Lock()
		defer n.mu.Unlock()
		n.calls = append(n.calls, packs.Finished{Call: call, Value: v, Err: err})
	}()
	return call, nil
}

func (n *native) Strict() error { return nil }

func (n *native) Declare([]string) error { return nil }

func (n *native) Finished() []packs.Finished {
	n.mu.Lock()
	defer n.mu.Unlock()
	calls := n.calls
	n.calls = nil
	return calls
}

// The window the page is drawn in. A new Windows Terminal window is this
// big; size changes it for one test.
var cols, rows = 120, 30

func size(t *testing.T, c, r int) {
	oldC, oldR := cols, rows
	cols, rows = c, r
	t.Cleanup(func() { cols, rows = oldC, oldR })
}

// screen is the page the player would show, driven by hand.
type screen struct {
	t    *testing.T
	comp *gooey.Composer
	disp *gooey.Dispatcher
	ctx  *markup.Context
}

// onlyHost is the one address the page asks.
const onlyHost = "https://api.coingecko.com"

// page is the page as build.sh fills it in, but for the digests.
func page(t *testing.T) fstest.MapFS {
	t.Helper()
	packrt.Register(stockscore.Impl)
	src, err := os.ReadFile("../../player/samples/stocks.gooey")
	if err != nil {
		t.Fatal(err)
	}
	src = regexp.MustCompile(`Digest="@[a-z]+@"`).ReplaceAll(src, []byte(`Digest="sha256:`+strings.Repeat("1", 64)+`"`))
	return fstest.MapFS{"stocks.gooey": {Data: src}}
}

// open is the page asking url in place of the price service.
func open(t *testing.T, url string) *screen {
	t.Helper()
	s := &screen{t: t, disp: gooey.NewDispatcher()}
	content, ctx, err := load.Document(page(t), "stocks.gooey", s.disp, &native{})
	if err != nil {
		t.Fatal(err)
	}
	s.ctx = ctx
	root, err := content.Build()
	if err != nil {
		t.Fatal(err)
	}
	if real := ctx.Values["Url"].(*prop.Property[string]).Get(); !strings.HasPrefix(real, onlyHost+"/") {
		t.Fatalf("the page asks %s, not %s", real, onlyHost)
	}
	ctx.Values["Url"].(*prop.Property[string]).Set(url)
	s.comp = gooey.NewComposer(root, cols, rows)
	s.comp.SetCaps(term.Caps{Color: render.TrueColor, CellW: 10, CellH: 20})
	s.comp.SetGraphics(graphics.Sixel{})
	s.comp.Frame()
	return s
}

func (s *screen) text() string {
	s.comp.Frame()
	var b strings.Builder
	for y := range rows {
		b.WriteString(strings.TrimRight(render.RowText(s.comp.Cells(), y), " ") + "\n")
	}
	return b.String()
}

// click presses the middle of the named button, whose answer comes from a
// pack and so on a later turn, and waits for it.
func (s *screen) click(name string) {
	s.t.Helper()
	b, ok := s.ctx.Named[name].(interface{ Bounds() gooey.Rect })
	if !ok {
		s.t.Fatalf("no element named %q", name)
	}
	r := b.Bounds()
	if r.W == 0 || r.H == 0 {
		s.t.Fatalf("%q is not on the screen", name)
	}
	for _, k := range []input.MouseKind{input.MousePress, input.MouseRelease} {
		s.comp.HandleMouse(input.MouseEvent{X: r.X + r.W/2, Y: r.Y + r.H/2, Button: input.ButtonLeft, Kind: k})
	}
	for late := time.Now().Add(10 * time.Second); s.disp.Drain() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(late) {
			s.t.Fatalf("%q: no answer", name)
		}
	}
	s.comp.Frame()
}

func (s *screen) shows(want ...string) {
	s.t.Helper()
	got := s.text()
	for _, w := range want {
		if !strings.Contains(got, w) {
			s.t.Errorf("the screen does not show %q:\n%s", w, got)
		}
	}
}

func (s *screen) hides(not ...string) {
	s.t.Helper()
	got := s.text()
	for _, w := range not {
		if strings.Contains(got, w) {
			s.t.Errorf("the screen shows %q:\n%s", w, got)
		}
	}
}

func (s *screen) set(name, v string) { s.ctx.Values[name].(*prop.Property[string]).Set(v) }
func (s *screen) pick(i int)         { s.ctx.Values["Pick"].(*prop.Property[int]).Set(i) }

// service answers as CoinGecko does. body and code can change between
// calls.
type service struct {
	body string
	code int
}

func (v *service) start(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v.code != 0 {
			w.WriteHeader(v.code)
			return
		}
		w.Write([]byte(v.body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// answer is a service answer with these prices for Apple and Tesla, a
// week that ran from 100 to 200, at 3 PM in New York on a Tuesday.
func answer(apple, tesla float64) string {
	return fmt.Sprintf(`[{"id":"apple-xstock","symbol":"aaplx","current_price":%v,"price_change_percentage_24h":-1.5,
		"last_updated":"2026-12-22T20:00:00.000Z","sparkline_in_7d":{"price":[150,100,200,150]}},
		{"id":"tesla-xstock","symbol":"tslax","current_price":%v,"price_change_percentage_24h":2.25,
		"last_updated":"2026-12-22T19:59:00.000Z","sparkline_in_7d":{"price":[100,200]}}]`, apple, tesla)
}

var update = flag.Bool("update", false, "write testdata/stocks.txt from the native pack")

// The Rust host's the_stocks_page_renders_through_wasm draws the page
// through the packs' WASM builds and compares it with the same file.
func TestThePagesFirstScreen(t *testing.T) {
	got, err := load.Snapshot(page(t), "stocks.gooey", &native{}, 110, 30)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "stocks.txt")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("the page reads\n%s\nwant (%s)\n%s", got, golden, want)
	}
}

func TestThePageBeforeAnyPrices(t *testing.T) {
	s := open(t, "http://127.0.0.1:1/")
	s.shows("PLAY MONEY", "not advice", "Powered by CoinGecko", "No prices yet. Press Get prices.",
		"worth $10,000.00", "cash $10,000.00", "your AAPLx: none yet")
	s.hides("LOW for this week", "HIGH for this week", "Prices from", "NaN", "ERROR")
	s.click("buy")
	s.shows("Nothing traded: there are no prices to trade at.", "cash $10,000.00")
}

func TestBuyLowSellHigh(t *testing.T) {
	v := &service{body: answer(110, 150)}
	s := open(t, v.start(t))
	s.click("get")
	s.shows("Prices from Tue Dec 22, 3:00 PM, New York time.", "The stock exchange was open then.",
		"Apple (AAPLx)", "$110.00", "▼ 1.50%", "▲ 2.25%", "LOW for this week",
		"week's low $100.00", "week's high $200.00", "cash buys up to 90")
	s.hides("HIGH for this week", "in the middle of its week", "No prices yet")

	s.set("Qty", "10")
	s.click("buy")
	s.shows("Bought 10 AAPLx for $1,100.00.", "cash $8,900.00", "worth $10,000.00", "your AAPLx: 10 at $110.00 each")

	v.body = answer(190, 150)
	s.click("get")
	s.shows("HIGH for this week", "worth $10,800.00", "+$800.00", "$190.00")
	s.hides("LOW for this week")

	s.set("Qty", "4")
	s.click("sell")
	s.shows("Sold 4 AAPLx for $760.00, for $320.00 more than you paid.", "cash $9,660.00", "your AAPLx: 6 at $110.00 each", "1 of 1 sales made money")

	v.body = answer(105, 150)
	s.click("get")
	s.click("all")
	s.shows("Sold 6 AAPLx for $630.00, for $30.00 less than you paid.", "cash $10,290.00", "your AAPLx: none yet", "1 of 2 sales made money", "+$290.00")

	s.click("new")
	s.shows("cash $10,000.00", "no sales yet")
	s.hides("Sold 6")
}

func TestWhatThePageRefuses(t *testing.T) {
	v := &service{body: answer(110, 150)}
	s := open(t, v.start(t))
	s.click("get")
	for _, c := range []struct{ qty, press, want string }{
		{"91", "buy", "Not enough play money: 91 AAPLx cost $10,010.00, and you have $10,000.00."},
		{"1", "sell", "You have no AAPLx to sell."},
		{"0", "buy", "Type a whole number of shares"},
		{"-3", "buy", "Type a whole number of shares"},
		{"2.5", "buy", "Type a whole number of shares"},
		{"lots", "buy", "Type a whole number of shares"},
		{"", "buy", "Type a whole number of shares"},
		{"99999999999999999999", "buy", "Type a whole number of shares"},
	} {
		s.set("Qty", c.qty)
		s.click(c.press)
		s.shows(c.want, "cash $10,000.00")
	}
	s.set("Qty", "2")
	s.click("buy")
	s.hides("Type a whole number")
	s.set("Qty", "3")
	s.click("sell")
	s.shows("You hold 2 AAPLx, so you can't sell 3.", "cash $9,780.00")
	s.pick(2)
	s.click("buy")
	s.shows("Nothing traded: there is no price for NVDAx.", "your NVDAx: none yet", "cash $9,780.00")
}

func TestAServiceThatFails(t *testing.T) {
	v := &service{body: answer(110, 150)}
	s := open(t, v.start(t))
	s.click("get")
	s.click("buy")
	s.shows("cash $9,450.00")
	for _, c := range []struct {
		code       int
		body, want string
	}{
		{429, "", "too many calls. Wait a minute"},
		{503, "", "Couldn't get prices: 503 Service Unavailable"},
		{0, "<html>busy</html>", "sent something that isn't prices"},
		{0, "[]", "answered with no prices"},
		{0, `[{"id":"apple-xstock","current_price":null}]`, "answered with no prices"},
		{0, `[{"id":"apple-xstock","current_price":-4}]`, "answered with no prices"},
	} {
		v.code, v.body = c.code, c.body
		s.click("get")
		s.shows(c.want, "cash $9,450.00", "worth $10,000.00")
		s.hides("▼ 1.50%", "Prices from", "LOW for this week")
		s.click("sell")
		s.shows("Nothing traded: there are no prices to trade at.", "cash $9,450.00")
	}
	v.code, v.body = 0, answer(120, 150)
	s.click("get")
	s.shows("worth $10,050.00")
}

func TestPracticeIsPlainlyMadeUp(t *testing.T) {
	v := &service{body: answer(110, 150)}
	s := open(t, v.start(t))
	s.click("demo")
	s.shows("MADE-UP PRICES for practice. This is not the market.")
	s.hides("Prices from", "stock exchange was")
	first := s.text()
	s.click("buy")
	s.shows("Bought 5 AAPLx")
	s.click("demo")
	if s.text() == first {
		t.Error("a second press did not move the prices")
	}
	s.click("get")
	s.shows("Prices from")
	s.click("buy")
	s.shows("This game uses made-up prices. Press New game to play with live ones.")
	s.click("new")
	s.click("buy")
	s.shows("Bought 5 AAPLx for $550.00.")
}

// Nothing is cut off, from the smallest window the page is for up to a
// maximized one, and the panels and the chart take the room there is: a
// four-figure price with a two-figure change is the widest row, and the time
// of a closed exchange the widest line.
func TestThePageFits(t *testing.T) {
	for _, w := range []struct {
		name       string
		cols, rows int
	}{
		{"the smallest", 110, 30},
		{"a new Web window", 111, 40},
		{"a new Windows Terminal", 120, 30},
		{"a maximized window", 213, 56},
	} {
		t.Run(w.name, func(t *testing.T) {
			size(t, w.cols, w.rows)
			late := regexp.MustCompile(`20\d\d-\d\d-\d\dT[0-9:.]+Z`).ReplaceAllString(answer(1234.56, 150), "2026-12-24T03:05:00Z")
			v := &service{body: strings.Replace(late, ":-1.5", ":-11.86", 1)}
			s := open(t, v.start(t))
			s.click("get")
			got := s.text()
			for _, want := range []string{"$1,234.56 ▼ 11.86%", "but these tokens still trade.", "- - what yours cost", "[ New game ]", "ctrl+c quits", "─ tokens that track the shares ─"} {
				if !strings.Contains(got, want) {
					t.Errorf("%q is cut off:\n%s", want, got)
				}
			}
			right := 0
			for _, line := range strings.Split(got, "\n") {
				for _, pair := range []string{"╭╮", "╰╯"} {
					open, shut := string([]rune(pair)[0]), string([]rune(pair)[1])
					if strings.Count(line, open) != strings.Count(line, shut) {
						t.Errorf("a panel's corner is off the screen: %s", line)
					}
				}
				right = max(right, len([]rune(line)))
			}
			if right < w.cols-2 {
				t.Errorf("the page is %d columns wide in a window of %d", right, w.cols)
			}
			b := s.find().Bounds()
			if wantW, wantH := w.cols-49, w.rows-17; b.W < wantW-2 || b.H < wantH-2 {
				t.Errorf("the chart is %d by %d cells in a window of %d by %d", b.W, b.H, w.cols, w.rows)
			}
		})
	}
}

func TestThePicturesAreReal(t *testing.T) {
	v := &service{body: answer(110, 150)}
	s := open(t, v.start(t))
	s.click("get")
	f, _ := s.comp.Frame()
	if n := len(f.Placements()); n != 9 {
		t.Fatalf("%d pictures, want the chart and eight strips", n)
	}
	im := s.find()
	before := im.Src.Get()
	if b := before.Bounds(); b.Dx() != 710 || b.Dy() != 260 {
		t.Fatalf("the chart is %v", b)
	}
	s.pick(1)
	s.comp.Frame()
	if im.Src.Get() == before {
		t.Error("another stock did not change the chart")
	}
}

// find is the page's chart, the tallest picture on it.
func (s *screen) find() *components.Image {
	s.t.Helper()
	var out *components.Image
	var walk func(c gooey.Component)
	walk = func(c gooey.Component) {
		if im, ok := c.(*components.Image); ok && im.Rows.Get() > 1 {
			out = im
		}
		if p, ok := c.(interface{ ChildComponents() []gooey.Component }); ok {
			for _, k := range p.ChildComponents() {
				walk(k)
			}
		}
	}
	walk(s.comp.Root())
	if out == nil {
		s.t.Fatal("no chart on the page")
	}
	return out
}
