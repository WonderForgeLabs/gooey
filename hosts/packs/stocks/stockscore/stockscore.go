// Package stockscore is the stocks pack's logic: it reads the price
// service's answer, keeps a play-money game, and draws the charts. The
// money is pretend and nothing here can place an order anywhere. The pack
// asks for no network: the page fetches the answer with the net pack and
// passes it in.
package stockscore

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
)

// function is one function: what it takes, and either its text or its
// picture.
type function struct {
	name    string
	takes   string
	event   bool
	text    func(a []string) string
	picture func(a []string) ([]byte, error)
}

func (f function) arity() int {
	if f.takes == "" {
		return 0
	}
	return strings.Count(f.takes, ",") + 1
}

// functions is the inventory, in the order an unknown name's error lists.
var functions = []function{
	{name: "Status", takes: "prices", text: func(a []string) string { return status(a[0]) }},
	{name: "Trouble", takes: "prices", text: func(a []string) string { return trouble(a[0]) }},
	{name: "Exchange", takes: "prices", text: func(a []string) string { return exchange(a[0]) }},
	{name: "DemoNote", takes: "prices", text: func(a []string) string { return demoNote(a[0]) }},
	{name: "Name", takes: "pick", text: func(a []string) string { s, _ := picked(a[0]); return s.Name }},
	{name: "Ticker", takes: "pick", text: func(a []string) string { s, _ := picked(a[0]); return s.Ticker }},
	{name: "Price", takes: "prices, pick", text: withQuote("—", func(q quote) string { return dollars(q.cents) })},
	{name: "Up", takes: "prices, pick", text: withQuote("", func(q quote) string { return moved(q, true) })},
	{name: "Down", takes: "prices, pick", text: withQuote("", func(q quote) string { return moved(q, false) })},
	{name: "Low", takes: "prices, pick", text: withQuote("—", func(q quote) string { l, _ := q.span(); return dollars(cents(l)) })},
	{name: "High", takes: "prices, pick", text: withQuote("—", func(q quote) string { _, h := q.span(); return dollars(cents(h)) })},
	{name: "NearLow", takes: "prices, pick", text: withQuote("", func(q quote) string { return signal(q, 0) })},
	{name: "Between", takes: "prices, pick", text: withQuote("", func(q quote) string { return signal(q, 1) })},
	{name: "NearHigh", takes: "prices, pick", text: withQuote("", func(q quote) string { return signal(q, 2) })},
	{name: "Cash", takes: "game", text: withGame(func(g *game, a []string) string { return dollars(g.Cash) })},
	{name: "Worth", takes: "game, prices", text: withGame(func(g *game, a []string) string { return dollars(g.worth(bookOrNil(a[1]))) })},
	{name: "Ahead", takes: "game, prices", text: withGame(func(g *game, a []string) string { return apart(g.worth(bookOrNil(a[1]))-startCents, true) })},
	{name: "Behind", takes: "game, prices", text: withGame(func(g *game, a []string) string { return apart(g.worth(bookOrNil(a[1]))-startCents, false) })},
	{name: "Held", takes: "game, pick", text: withGame(func(g *game, a []string) string { return held(g, a[1]) })},
	{name: "HeldAhead", takes: "game, prices, pick", text: withGame(func(g *game, a []string) string { return heldApart(g, a[1], a[2], true) })},
	{name: "HeldBehind", takes: "game, prices, pick", text: withGame(func(g *game, a []string) string { return heldApart(g, a[1], a[2], false) })},
	{name: "Afford", takes: "game, prices, pick", text: withGame(func(g *game, a []string) string { return afford(g, a[1], a[2]) })},
	{name: "Did", takes: "game", text: withGame(func(g *game, a []string) string { return note(g, false) })},
	{name: "Refused", takes: "game", text: func(a []string) string { return refused(a[0]) }},
	{name: "Score", takes: "game", text: withGame(func(g *game, a []string) string { return score(g) })},
	{name: "Chart", takes: "prices, pick, game", picture: func(a []string) ([]byte, error) { return chart(a[0], a[1], a[2]) }},
	{name: "Spark", takes: "prices, pick", picture: func(a []string) ([]byte, error) { return spark(a[0], a[1]) }},
	{name: "Buy", takes: "game, prices, pick, shares", event: true, text: func(a []string) string { return Buy(a[0], a[1], a[2], a[3]) }},
	{name: "Sell", takes: "game, prices, pick, shares", event: true, text: func(a []string) string { return Sell(a[0], a[1], a[2], a[3]) }},
	{name: "NewGame", takes: "", event: true, text: func([]string) string { return "" }},
	{name: "Demo", takes: "prices", event: true, text: func(a []string) string { return Demo(a[0]) }},
}

// Impl is the pack.
var Impl = func() packrt.Impl {
	fns := make([]packrt.Function, len(functions))
	for i, f := range functions {
		fns[i] = packrt.Function{Name: f.name, Value: !f.event, Event: f.event}
		if f.picture != nil {
			fns[i].Types = &packrt.Types{Returns: packrt.KindImage}
		}
	}
	return packrt.Impl{Functions: fns, Check: check, Call: call}
}()

func find(name string) (function, error) {
	names := make([]string, len(functions))
	for i, f := range functions {
		if f.name == name {
			return f, nil
		}
		names[i] = f.name
	}
	return function{}, fmt.Errorf("unknown function %q; stocks provides: %s", name, strings.Join(names, ", "))
}

func check(name string, args []pure.Arg) error {
	f, err := find(name)
	if err != nil {
		return err
	}
	if len(args) != f.arity() {
		return fmt.Errorf("%s takes (%s), got %d arguments", name, f.takes, len(args))
	}
	return nil
}

func call(name string, in []packrt.Value) (packrt.Value, error) {
	f, err := find(name)
	if err != nil {
		return packrt.Value{}, err
	}
	args := packrt.Texts(in)
	if len(args) != f.arity() {
		return packrt.Value{}, fmt.Errorf("%s takes (%s), got %d arguments", name, f.takes, len(args))
	}
	if f.picture != nil {
		p, err := f.picture(args)
		return packrt.Value{Kind: packrt.KindImage, Text: string(p)}, err
	}
	return packrt.Text(f.text(args)), nil
}

func withQuote(none string, f func(quote) string) func([]string) string {
	return func(a []string) string {
		if q, ok := quoted(a[0], a[1]); ok {
			return f(q)
		}
		return none
	}
}

func withGame(f func(*game, []string) string) func([]string) string {
	return func(a []string) string {
		g, err := readGame(a[0])
		if err != nil {
			return ""
		}
		return f(g, a)
	}
}

func picked(pick string) (Stock, bool) {
	i, err := strconv.Atoi(strings.TrimSpace(pick))
	if err != nil || i < 0 || i >= len(Stocks) {
		return Stock{}, false
	}
	return Stocks[i], true
}

func quoted(body, pick string) (quote, bool) {
	s, ok := picked(pick)
	b, err := read(body)
	if !ok || err != nil {
		return quote{}, false
	}
	q, ok := b.quotes[s.ID]
	return q, ok
}

func bookOrNil(body string) *book {
	b, _ := read(body)
	return b
}

func cents(d float64) int64 { return int64(math.Round(d * 100)) }

func status(body string) string {
	b, err := read(body)
	switch {
	case err != nil:
		return ""
	case b.demo:
		return "MADE-UP PRICES for practice. This is not the market."
	case b.newest().IsZero():
		return "Live prices. The service didn't say how old they are."
	}
	return "Prices from " + newYork(b.newest()).Format("Mon Jan 2, 3:04 PM") + ", New York time."
}

func trouble(body string) string {
	if _, err := read(body); err != nil {
		return err.Error()
	}
	return ""
}

func exchange(body string) string {
	b, err := read(body)
	switch {
	case err != nil || b.demo || b.newest().IsZero():
		return ""
	case exchangeOpen(b.newest()):
		return "The stock exchange was open then."
	}
	return "The exchange was closed, but these tokens still trade."
}

func demoNote(body string) string {
	if b, err := read(body); err == nil && b.demo {
		return "Each press of Practice moves them on six hours."
	}
	return ""
}

func moved(q quote, up bool) string {
	switch r := math.Round(q.change*100) / 100; {
	case up && r >= 0:
		return fmt.Sprintf("▲ %.2f%%", r)
	case !up && r < 0:
		return fmt.Sprintf("▼ %.2f%%", -r)
	}
	return ""
}

// signal is the sentence for one third of the page's sign: 0 for the
// bottom quarter of the week's range, 2 for the top, 1 for the rest.
func signal(q quote, which int) string {
	p, ok := q.place()
	at := 1
	switch {
	case !ok:
	case p <= 0.25:
		at = 0
	case p >= 0.75:
		at = 2
	}
	if at != which {
		return ""
	}
	return [...]string{"LOW for this week", "in the middle of its week", "HIGH for this week"}[at]
}

func apart(d int64, ahead bool) string {
	switch {
	case ahead && d == 0:
		return "even"
	case ahead && d > 0:
		return "+" + dollars(d)
	case !ahead && d < 0:
		return dollars(d)
	}
	return ""
}

func held(g *game, pick string) string {
	s, ok := picked(pick)
	h := g.Held[s.ID]
	if !ok || h.Shares == 0 {
		return "none yet"
	}
	return fmt.Sprintf("%s at %s each", whole(h.Shares), dollars((h.Cost+h.Shares/2)/h.Shares))
}

func heldApart(g *game, body, pick string, ahead bool) string {
	s, _ := picked(pick)
	h := g.Held[s.ID]
	b, err := read(body)
	if h.Shares == 0 || err != nil || b.demo != g.Demo {
		return ""
	}
	q, ok := b.quotes[s.ID]
	if !ok {
		return ""
	}
	return apart(h.Shares*q.cents-h.Cost, ahead)
}

func afford(g *game, body, pick string) string {
	q, ok := quoted(body, pick)
	if !ok {
		return "—"
	}
	return whole(min(g.Cash/q.cents, maxShares))
}

func note(g *game, refused bool) string {
	if g.Refused != refused {
		return ""
	}
	return g.Note
}

func refused(gameText string) string {
	g, err := readGame(gameText)
	if err != nil {
		return err.Error()
	}
	return note(g, true)
}

func score(g *game) string {
	if g.Sales == 0 {
		return "no sales yet"
	}
	return fmt.Sprintf("%d of %d sales made money", g.Wins, g.Sales)
}
