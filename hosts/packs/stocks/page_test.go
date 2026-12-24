package main_test

import (
	"encoding/json"
	"fmt"
	"io"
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
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	"github.com/WonderForgeLabs/gooey/hosts/packs/stocks/stockscore"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/hosts/player/web"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// native is the player's view of the pack without the WebAssembly: the
// same calls, answered by packrt in this process.
type native struct{}

func (native) Load(id, source, digest string) ([]packs.Function, error) {
	var out []packs.Function
	for _, f := range packrt.Describe() {
		var p packs.Position
		if f.Value {
			p |= packs.ValuePosition
		}
		if f.Event {
			p |= packs.EventPosition
		}
		out = append(out, packs.Function{Name: f.Name, Positions: p})
	}
	return out, nil
}

func (native) Check(id, fn string, args []packs.Shape) error {
	in := make([]packrt.Shape, len(args))
	for i, a := range args {
		in[i] = packrt.Shape(a)
	}
	if err := packrt.Check(fn, in); err != nil {
		return &packs.Failure{Kind: packs.FailPack, Message: err.Message}
	}
	return nil
}

func (native) Call(id, fn string, args []packs.Value) (packs.Value, error) {
	in := make([]packrt.Value, len(args))
	for i, a := range args {
		in[i] = packrt.Value{Kind: packrt.Kind(a.Kind), Text: a.Text}
	}
	v, err := packrt.Call(fn, in)
	if err != nil {
		return packs.Value{}, &packs.Failure{Kind: packs.FailPack, Message: err.Message}
	}
	return packs.Value{Kind: packs.Kind(v.Kind), Text: v.Text, Image: v.Image}, nil
}

// ended is the event calls that answered since they were last asked for.
var ended struct {
	sync.Mutex
	calls []packs.Finished
	last  uint64
}

func (n native) Start(id, fn string, args []packs.Value) (uint64, error) {
	v, err := n.Call(id, fn, args)
	ended.Lock()
	defer ended.Unlock()
	ended.last++
	ended.calls = append(ended.calls, packs.Finished{Call: ended.last, Value: v, Err: err})
	return ended.last, nil
}

// started is how many event calls the pack has been given.
func started() uint64 {
	ended.Lock()
	defer ended.Unlock()
	return ended.last
}

func (native) Finished() []packs.Finished {
	ended.Lock()
	defer ended.Unlock()
	calls := ended.calls
	ended.calls = nil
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

// onlyHost is the one place the page may reach.
const onlyHost = "api.coingecko.com"

// network stands in for the player's host: it checks what the page
// declared, then asks the test's own server.
func network(t *testing.T) web.Host {
	var mu sync.Mutex
	answers := map[uint32]string{}
	next := uint32(0)
	return web.Host{
		Start: func(request string) uint32 {
			var r struct {
				URL   string
				Hosts []string
			}
			if err := json.Unmarshal([]byte(request), &r); err != nil || len(r.Hosts) != 1 || r.Hosts[0] != onlyHost {
				t.Errorf("the page declares %v (%v), want %s alone", r.Hosts, err, onlyHost)
			}
			mu.Lock()
			next++
			id := next
			mu.Unlock()
			go func() {
				out := map[string]any{}
				if resp, err := http.Get(r.URL); err != nil {
					out["error"] = err.Error()
				} else {
					b, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					out["status"], out["body"] = resp.StatusCode, string(b)
				}
				text, _ := json.Marshal(out)
				mu.Lock()
				defer mu.Unlock()
				answers[id] = string(text)
			}()
			return id
		},
		Take: func(id uint32) []string {
			mu.Lock()
			defer mu.Unlock()
			if a, ok := answers[id]; ok {
				delete(answers, id)
				return []string{a}
			}
			return nil
		},
	}
}

func open(t *testing.T, url string) *screen {
	t.Helper()
	load.Net = network(t)
	t.Cleanup(func() { load.Net = web.Host{} })
	packrt.Register(stockscore.Impl)
	src, err := os.ReadFile("../../player/samples/stocks.gooey")
	if err != nil {
		t.Fatal(err)
	}
	src = regexp.MustCompile(`Digest="@stocks@"`).ReplaceAll(src, []byte(`Digest="sha256:`+strings.Repeat("1", 64)+`"`))
	s := &screen{t: t, disp: gooey.NewDispatcher()}
	content, ctx, err := load.Document(fstest.MapFS{"stocks.gooey": {Data: src}}, "stocks.gooey", s.disp, native{})
	if err != nil {
		t.Fatal(err)
	}
	s.ctx = ctx
	root, err := content.Build()
	if err != nil {
		t.Fatal(err)
	}
	if real := ctx.Values["Url"].(*prop.Property[string]).Get(); !strings.HasPrefix(real, "https://"+onlyHost+"/") {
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

// click presses the middle of the named element with the mouse, and
// returns how many deliveries it has already run.
func (s *screen) click(name string) int {
	s.t.Helper()
	b, ok := s.ctx.Named[name].(interface{ Bounds() gooey.Rect })
	if !ok {
		s.t.Fatalf("no element named %q", name)
	}
	r := b.Bounds()
	if r.W == 0 || r.H == 0 {
		s.t.Fatalf("%q is not on the screen", name)
	}
	before := started()
	for _, k := range []input.MouseKind{input.MousePress, input.MouseRelease} {
		s.comp.HandleMouse(input.MouseEvent{X: r.X + r.W/2, Y: r.Y + r.H/2, Button: input.ButtonLeft, Kind: k})
	}
	n := s.disp.Drain()
	if started() != before {
		// The pack's answer comes on a later turn (packs.Host.Start).
		for late := time.Now().Add(5 * time.Second); n == 0; n = s.disp.Drain() {
			if time.Now().After(late) {
				s.t.Fatalf("%q: no answer from the pack", name)
			}
			time.Sleep(time.Millisecond)
		}
	}
	s.comp.Frame()
	return n
}

// get presses Get prices and waits for the answer to land.
func (s *screen) get() {
	s.t.Helper()
	if s.click("get") > 0 {
		return // a quick answer, already in
	}
	// A wake can be left over from a button's own delivery, already
	// drained, so only a drain that ran something is the answer.
	late := time.After(5 * time.Second)
	for {
		select {
		case <-s.disp.Wake():
			if s.disp.Drain() > 0 {
				return
			}
		case <-late:
			s.t.Fatal("no answer from the price service")
		}
	}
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

// shot saves the cells and the sixel each picture becomes, for a drawing
// of the screen, when STOCKS_SHOTS names a directory.
func (s *screen) shot(name string) {
	s.t.Helper()
	dir := os.Getenv("STOCKS_SHOTS")
	if dir == "" {
		return
	}
	s.comp.Invalidate()
	f, _ := s.comp.Frame()
	type cell struct {
		T      string
		Fg, Bg *[3]uint8
		Bold   bool
		Rev    bool
	}
	rgb := func(c render.Color) *[3]uint8 {
		if !c.Set {
			return nil
		}
		return &[3]uint8{c.R, c.G, c.B}
	}
	var out struct {
		Cols, Rows int
		Cells      [][]cell
		Pictures   []map[string]any
	}
	out.Cols, out.Rows = cols, rows
	for y := range rows {
		var row []cell
		for x := range cols {
			c := s.comp.Cells().At(x, y)
			row = append(row, cell{c.Text(), rgb(c.Style.Fg), rgb(c.Style.Bg), c.Style.Bold, c.Style.Reverse})
		}
		out.Cells = append(out.Cells, row)
	}
	for _, p := range f.Placements() {
		var b []byte
		if err := (graphics.Sixel{}).Encode(&b, p.Img, p.Cols, p.Rows, 10, 20); err != nil {
			s.t.Fatal(err)
		}
		out.Pictures = append(out.Pictures, map[string]any{"Col": p.Col, "Row": p.Row, "Sixel": b})
	}
	data, err := json.Marshal(out)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o644); err != nil {
		s.t.Fatal(err)
	}
}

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

func TestThePageBeforeAnyPrices(t *testing.T) {
	s := open(t, "http://127.0.0.1:1/")
	s.shows("PLAY MONEY", "not advice", "Powered by CoinGecko", "No prices yet. Press Get prices.",
		"worth $10,000.00", "cash $10,000.00", "your AAPLx: none yet")
	s.hides("LOW for this week", "HIGH for this week", "Prices from", "NaN", "ERROR")
	s.click("buy")
	s.shows("Nothing traded: there are no prices to trade at.", "cash $10,000.00")
	s.shot("empty")
}

func TestBuyLowSellHigh(t *testing.T) {
	v := &service{body: answer(110, 150)}
	s := open(t, v.start(t))
	s.get()
	s.shows("Prices from Tue Dec 22, 3:00 PM, New York time.", "The stock exchange was open then.",
		"Apple (AAPLx)", "$110.00", "▼ 1.50%", "▲ 2.25%", "LOW for this week",
		"week's low $100.00", "week's high $200.00", "cash buys up to 90")
	s.hides("HIGH for this week", "in the middle of its week", "No prices yet")

	s.set("Qty", "10")
	s.click("buy")
	s.shows("Bought 10 AAPLx for $1,100.00.", "cash $8,900.00", "worth $10,000.00", "your AAPLx: 10 at $110.00 each")

	v.body = answer(190, 150)
	s.get()
	s.shows("HIGH for this week", "worth $10,800.00", "+$800.00", "$190.00")
	s.hides("LOW for this week")

	s.set("Qty", "4")
	s.click("sell")
	s.shows("Sold 4 AAPLx for $760.00, for $320.00 more than you paid.", "cash $9,660.00", "your AAPLx: 6 at $110.00 each", "1 of 1 sales made money")

	v.body = answer(105, 150)
	s.get()
	s.click("all")
	s.shows("Sold 6 AAPLx for $630.00, for $30.00 less than you paid.", "cash $10,290.00", "your AAPLx: none yet", "1 of 2 sales made money", "+$290.00")

	s.click("new")
	s.shows("cash $10,000.00", "no sales yet")
	s.hides("Sold 6")
}

func TestWhatThePageRefuses(t *testing.T) {
	v := &service{body: answer(110, 150)}
	s := open(t, v.start(t))
	s.get()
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
	s.get()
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
		s.get()
		s.shows(c.want, "cash $9,450.00", "worth $10,000.00")
		s.hides("▼ 1.50%", "Prices from", "LOW for this week")
		s.click("sell")
		s.shows("Nothing traded: there are no prices to trade at.", "cash $9,450.00")
	}
	s.shot("trouble")
	v.code, v.body = 0, answer(120, 150)
	s.get()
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
	s.shot("practice")
	s.get()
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
			s.get()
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
	s.get()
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

// TestWithTheServicesOwnAnswer plays with an answer saved from the
// service, when STOCKS_ANSWER names one.
func TestWithTheServicesOwnAnswer(t *testing.T) {
	file := os.Getenv("STOCKS_ANSWER")
	if file == "" {
		t.Skip("STOCKS_ANSWER is not set")
	}
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	s := open(t, (&service{body: string(body)}).start(t))
	s.get()
	s.shot("live-1-prices")
	s.click("buy")
	s.pick(1)
	s.set("Qty", "3")
	s.click("buy")
	s.shot("live-2-bought")
	t.Log("\n" + s.text())
}
