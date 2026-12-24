package stockscore

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// Stock is one entry of the page's list. ID is CoinGecko's id for the
// token that tracks the share, and Ticker the token's own symbol.
type Stock struct{ ID, Ticker, Name string }

// Stocks is the list a pick counts through, from 0.
var Stocks = []Stock{
	{"apple-xstock", "AAPLx", "Apple"},
	{"tesla-xstock", "TSLAx", "Tesla"},
	{"nvidia-xstock", "NVDAx", "Nvidia"},
	{"alphabet-xstock", "GOOGLx", "Alphabet"},
	{"amazon-xstock", "AMZNx", "Amazon"},
	{"microsoft-xstock", "MSFTx", "Microsoft"},
	{"meta-xstock", "METAx", "Meta"},
	{"sp500-xstock", "SPYx", "S&P 500"},
}

// quote is one stock's price in cents, its change over a day in percent,
// when the service last updated it, and a week of prices, oldest first.
type quote struct {
	cents  int64
	change float64
	at     time.Time
	week   []float64
}

// book is one answer from the service: a quote per priced stock, by ID.
type book struct {
	quotes map[string]quote
	demo   bool
}

// wire is the part of CoinGecko's /coins/markets entry the pack reads.
type wire struct {
	ID      string    `json:"id"`
	Price   *float64  `json:"current_price"`
	Change  *float64  `json:"price_change_percentage_24h"`
	Updated time.Time `json:"last_updated"`
	Spark   struct {
		Price []float64 `json:"price"`
	} `json:"sparkline_in_7d"`
	// Demo is this pack's own mark on a Demo answer.
	Demo bool `json:"gooey_demo,omitempty"`
}

// last is the previous read, because one refresh reads the same answer
// from every part of the page.
var last struct {
	body string
	book *book
	err  error
}

// read is body as a book, or why there is none, in words for the page.
func read(body string) (*book, error) {
	if last.body != body || (last.book == nil && last.err == nil) {
		last.body = strings.Clone(body)
		last.book, last.err = parse(body)
	}
	return last.book, last.err
}

func parse(body string) (*book, error) {
	switch {
	case strings.TrimSpace(body) == "":
		return nil, fmt.Errorf("No prices yet. Press Get prices.")
	case strings.HasPrefix(body, "ERROR:") && strings.HasPrefix(body[strings.LastIndex(body, ": ")+1:], " 429 "):
		return nil, fmt.Errorf("The price service says that was too many calls. Wait a minute, then try again.")
	case strings.HasPrefix(body, "ERROR:"):
		return nil, fmt.Errorf("Couldn't get prices: %s", clip(reason(body), 110))
	}
	var in []wire
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		return nil, fmt.Errorf("The price service sent something that isn't prices.")
	}
	b := &book{quotes: map[string]quote{}}
	for _, w := range in {
		if w.Price == nil || !(*w.Price > 0) || *w.Price > 1e9 {
			continue
		}
		q := quote{cents: int64(math.Round(*w.Price * 100)), at: w.Updated}
		if q.cents == 0 {
			continue
		}
		if w.Change != nil {
			q.change = *w.Change
		}
		for _, p := range w.Spark.Price {
			if p > 0 {
				q.week = append(q.week, p)
			}
		}
		b.quotes[w.ID] = q
		b.demo = b.demo || w.Demo
	}
	if len(b.quotes) == 0 {
		return nil, fmt.Errorf("The price service answered with no prices.")
	}
	return b, nil
}

// reason is a net:Get error without the address it opens with, which is
// long enough to push what went wrong off the page. The two forms are
// `GET <address>: 503 Service Unavailable` and `Get "<address>": <why>`.
func reason(body string) string {
	s := strings.TrimSpace(strings.TrimPrefix(body, "ERROR:"))
	if rest, ok := strings.CutPrefix(s, `Get "`); ok {
		if _, why, ok := strings.Cut(rest, `": `); ok {
			return why
		}
	}
	if rest, ok := strings.CutPrefix(s, "GET "); ok {
		if _, why, ok := strings.Cut(rest, ": "); ok {
			return why
		}
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// newest is the latest update time in the book.
func (b *book) newest() time.Time {
	var t time.Time
	for _, q := range b.quotes {
		if q.at.After(t) {
			t = q.at
		}
	}
	return t
}

// span is the lowest and highest price of the week, the current price
// included.
func (q quote) span() (low, high float64) {
	low = float64(q.cents) / 100
	high = low
	for _, p := range q.week {
		low, high = min(low, p), max(high, p)
	}
	return low, high
}

// place is where the price is between the week's low (0) and high (1),
// and false when the week shows no range to be in.
func (q quote) place() (float64, bool) {
	low, high := q.span()
	if len(q.week) < 2 || high-low < 0.01 {
		return 0, false
	}
	return (float64(q.cents)/100 - low) / (high - low), true
}

// newYork is t on New York's clock, by the US rule in force since 2007:
// daylight time from the second Sunday of March to the first of
// November, changing at 2 AM. A pack has no time zone files to ask.
func newYork(t time.Time) time.Time {
	y := t.UTC().Year()
	start := nth(y, time.March, time.Sunday, 2).Add(7 * time.Hour)  // 2 AM EST
	end := nth(y, time.November, time.Sunday, 1).Add(6 * time.Hour) // 2 AM EDT
	if u := t.UTC(); !u.Before(start) && u.Before(end) {
		return u.In(time.FixedZone("EDT", -4*3600))
	}
	return t.In(time.FixedZone("EST", -5*3600))
}

// nth is the n-th day of that weekday in the month, at midnight UTC.
func nth(y int, m time.Month, day time.Weekday, n int) time.Time {
	first := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	return first.AddDate(0, 0, (int(day-first.Weekday())+7)%7+7*(n-1))
}

// exchangeOpen says whether the New York Stock Exchange's regular
// session was on at t: 9:30 AM to 4 PM on weekdays, less its holidays,
// and until 1 PM on its early days.
func exchangeOpen(t time.Time) bool {
	ny := newYork(t)
	if d := ny.Weekday(); d == time.Saturday || d == time.Sunday || holiday(ny) {
		return false
	}
	m := ny.Hour()*60 + ny.Minute()
	end := 16 * 60
	if earlyClose(ny) {
		end = 13 * 60
	}
	return m >= 9*60+30 && m < end
}

func holiday(ny time.Time) bool {
	y, m, d := ny.Date()
	is := func(t time.Time) bool { return t.Month() == m && t.Day() == d }
	observed := func(month time.Month, day int) bool {
		t := time.Date(y, month, day, 0, 0, 0, 0, time.UTC)
		switch t.Weekday() {
		case time.Saturday:
			// The exchange does not move New Year's Day back into the old year.
			return month != time.January && is(t.AddDate(0, 0, -1))
		case time.Sunday:
			t = t.AddDate(0, 0, 1)
		}
		return is(t)
	}
	memorial := nth(y, time.June, time.Monday, 1).AddDate(0, 0, -7)
	return observed(time.January, 1) || observed(time.June, 19) ||
		observed(time.July, 4) || observed(time.December, 25) ||
		is(nth(y, time.January, time.Monday, 3)) || is(nth(y, time.February, time.Monday, 3)) ||
		is(goodFriday(y)) || is(memorial) ||
		is(nth(y, time.September, time.Monday, 1)) || is(nth(y, time.November, time.Thursday, 4))
}

func earlyClose(ny time.Time) bool {
	y, m, d := ny.Date()
	black := nth(y, time.November, time.Thursday, 4).AddDate(0, 0, 1)
	return (m == time.July && d == 3) || (m == time.December && d == 24) ||
		(m == black.Month() && d == black.Day())
}

// goodFriday is two days before Easter, by the anonymous Gregorian rule.
func goodFriday(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	h := (19*a + b - b/4 - (b-(b+8)/25+1)/3 + 15) % 30
	l := (32 + 2*(b%4) + 2*(c/4) - h - c%4) % 7
	n := h + l - 7*((a+11*h+22*l)/451) + 114
	return time.Date(y, time.Month(n/31), n%31+1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -2)
}
