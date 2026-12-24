package stockscore

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// startCents is the play money a new game has.
const startCents = 10_000_00

// maxShares is the most of one stock a game can hold, which keeps every
// product of a price and a count far inside an int64.
const maxShares = 1_000_000

// game is the page's one piece of state. It crosses as JSON text, and
// empty text is a new game. Money is in whole cents.
type game struct {
	Cash int64           `json:"cash"`
	Held map[string]lots `json:"held,omitempty"`
	// Demo says which prices the game was played with, once it traded.
	Demo   bool `json:"demo,omitempty"`
	Trades int  `json:"trades,omitempty"`
	// Sales and Wins count sales, and those for more than was paid.
	Sales int `json:"sales,omitempty"`
	Wins  int `json:"wins,omitempty"`
	// Note is what the last button did, and Refused that it did nothing.
	Note    string `json:"note,omitempty"`
	Refused bool   `json:"refused,omitempty"`
}

// lots is the shares held of one stock and what they cost in all.
type lots struct {
	Shares int64 `json:"n"`
	Cost   int64 `json:"cost"`
}

func readGame(s string) (*game, error) {
	if strings.TrimSpace(s) == "" {
		return &game{Cash: startCents, Held: map[string]lots{}}, nil
	}
	g := &game{}
	if err := json.Unmarshal([]byte(s), g); err != nil {
		return nil, fmt.Errorf("This game can't be read. Press New game.")
	}
	if g.Held == nil {
		g.Held = map[string]lots{}
	}
	return g, nil
}

func (g *game) text() string {
	b, _ := json.Marshal(g) // no field of a game can fail to marshal
	return string(b)
}

func (g *game) refuse(format string, a ...any) string {
	g.Note, g.Refused = fmt.Sprintf(format, a...), true
	return g.text()
}

func (g *game) done(format string, a ...any) string {
	g.Note, g.Refused = fmt.Sprintf(format, a...), false
	return g.text()
}

// order is what Buy and Sell share: the game, the stock and its quote,
// or the game's text with the reason nothing can be traded.
func order(gameText, body, pick string) (g *game, s Stock, q quote, refusal string) {
	g, err := readGame(gameText)
	if err != nil {
		return nil, s, q, gameText
	}
	s, ok := picked(pick)
	if !ok {
		return g, s, q, g.refuse("Pick a stock first.")
	}
	b, err := read(body)
	if err != nil {
		return g, s, q, g.refuse("Nothing traded: there are no prices to trade at.")
	}
	q, ok = b.quotes[s.ID]
	if !ok {
		return g, s, q, g.refuse("Nothing traded: there is no price for %s.", s.Ticker)
	}
	if g.Trades > 0 && g.Demo != b.demo {
		return g, s, q, g.refuse("This game uses %s prices. Press New game to play with %s ones.", kind(g.Demo), kind(b.demo))
	}
	g.Demo = b.demo
	return g, s, q, ""
}

func kind(demo bool) string {
	if demo {
		return "made-up"
	}
	return "live"
}

// count reads how many shares: a whole number from 1 to maxShares.
func count(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 10, 64)
	return n, err == nil && n >= 1 && n <= maxShares
}

const badCount = "Type a whole number of shares, from 1 to 1,000,000."

// Buy is the game after buying n shares at the quoted price.
func Buy(gameText, body, pick, shares string) string {
	g, s, q, no := order(gameText, body, pick)
	if no != "" {
		return no
	}
	n, ok := count(shares)
	if !ok {
		return g.refuse(badCount)
	}
	h := g.Held[s.ID]
	if h.Shares+n > maxShares {
		return g.refuse("A game holds at most 1,000,000 shares of one stock.")
	}
	cost := n * q.cents
	if cost > g.Cash {
		return g.refuse("Not enough play money: %s %s cost %s, and you have %s.", whole(n), s.Ticker, dollars(cost), dollars(g.Cash))
	}
	g.Cash -= cost
	g.Held[s.ID] = lots{h.Shares + n, h.Cost + cost}
	g.Trades++
	return g.done("Bought %s %s for %s.", whole(n), s.Ticker, dollars(cost))
}

// Sell is the game after selling n shares, or all of them for "all".
func Sell(gameText, body, pick, shares string) string {
	g, s, q, no := order(gameText, body, pick)
	if no != "" {
		return no
	}
	h := g.Held[s.ID]
	n := h.Shares
	if shares != "all" {
		var ok bool
		if n, ok = count(shares); !ok {
			return g.refuse(badCount)
		}
	}
	if h.Shares == 0 {
		return g.refuse("You have no %s to sell.", s.Ticker)
	}
	if n > h.Shares {
		return g.refuse("You hold %s %s, so you can't sell %s.", whole(h.Shares), s.Ticker, whole(n))
	}
	got := n * q.cents
	// The sold shares' part of the cost; the last sale takes the rest, so
	// no cent is lost to rounding.
	paid := h.Cost * n / h.Shares
	if n == h.Shares {
		paid = h.Cost
		delete(g.Held, s.ID)
	} else {
		g.Held[s.ID] = lots{h.Shares - n, h.Cost - paid}
	}
	g.Cash += got
	g.Trades++
	g.Sales++
	how := "for what you paid"
	switch d := got - paid; {
	case d > 0:
		g.Wins++
		how = "for " + dollars(d) + " more than you paid"
	case d < 0:
		how = "for " + dollars(-d) + " less than you paid"
	}
	return g.done("Sold %s %s for %s, %s.", whole(n), s.Ticker, dollars(got), how)
}

// worth is cash and holdings at the book's prices. A holding with no
// price, or prices of the other kind, counts at what it cost.
func (g *game) worth(b *book) int64 {
	total := g.Cash
	for id, h := range g.Held {
		q, ok := quote{}, false
		if b != nil && b.demo == g.Demo {
			q, ok = b.quotes[id]
		}
		if ok {
			total += h.Shares * q.cents
		} else {
			total += h.Cost
		}
	}
	return total
}

// dollars is cents as $1,234.56.
func dollars(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s$%s.%02d", sign, whole(c/100), c%100)
}

// whole is n with commas.
func whole(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
