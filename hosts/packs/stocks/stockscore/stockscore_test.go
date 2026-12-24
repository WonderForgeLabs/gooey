package stockscore

import (
	"bytes"
	"fmt"
	"hash/adler32"
	"image/png"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
)

func texts(args ...string) []packrt.Value {
	vs := make([]packrt.Value, len(args))
	for i, a := range args {
		vs[i] = packrt.Text(a)
	}
	return vs
}

// at is an answer with one price for Apple and this week before it.
func at(price float64, week ...float64) string {
	w := strings.Trim(strings.Join(strings.Fields(fmt.Sprint(week)), ","), "[]")
	return fmt.Sprintf(`[{"id":"apple-xstock","current_price":%v,"last_updated":"2026-12-22T20:00:00Z","sparkline_in_7d":{"price":[%s]}}]`, price, w)
}

// The money that leaves a holding is the money that went in, to the
// cent, however the shares are sold.
func TestNoCentIsLost(t *testing.T) {
	g := Buy("", at(33.33), "0", "7")
	g = Buy(g, at(10.01), "0", "4")
	for _, n := range []string{"1", "3", "2", "all"} {
		g = Sell(g, at(0.01), "0", n)
	}
	got, err := readGame(g)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(startCents - 7*3333 - 4*1001 + 11); got.Cash != want || len(got.Held) != 0 {
		t.Errorf("cash %d and %v held, want %d and none", got.Cash, got.Held, want)
	}
	if got.Sales != 4 || got.Wins != 0 {
		t.Errorf("%d of %d sales won", got.Wins, got.Sales)
	}
}

func TestSignalFollowsTheWeek(t *testing.T) {
	for _, c := range []struct {
		price float64
		week  []float64
		want  string
	}{
		{100, []float64{100, 200}, "LOW for this week"},
		{125, []float64{100, 200}, "LOW for this week"},
		{126, []float64{100, 200}, "in the middle of its week"},
		{175, []float64{100, 200}, "HIGH for this week"},
		{90, []float64{100, 200}, "LOW for this week"},
		{250, []float64{100, 200}, "HIGH for this week"},
		{100, []float64{100, 100}, "in the middle of its week"},
		{100, nil, "in the middle of its week"},
	} {
		var said []string
		for i := range 3 {
			q, ok := quoted(at(c.price, c.week...), "0")
			if !ok {
				t.Fatal("no quote")
			}
			if s := signal(q, i); s != "" {
				said = append(said, s)
			}
		}
		if len(said) != 1 || said[0] != c.want {
			t.Errorf("%v in %v says %q, want %q", c.price, c.week, said, c.want)
		}
	}
}

func TestTheExchangesHours(t *testing.T) {
	for _, c := range []struct {
		utc  string
		open bool
		why  string
	}{
		{"2026-12-22T14:29:00Z", false, "a minute before the bell, in winter"},
		{"2026-12-22T14:30:00Z", true, "9:30 AM EST"},
		{"2026-12-22T20:59:00Z", true, "3:59 PM EST"},
		{"2026-12-22T21:00:00Z", false, "4 PM EST"},
		{"2026-07-01T13:30:00Z", true, "9:30 AM EDT"},
		{"2026-07-01T20:00:00Z", false, "4 PM EDT"},
		{"2026-12-23T08:02:52Z", false, "the middle of the night"},
		{"2026-12-24T17:59:00Z", true, "Christmas Eve, 12:59 PM"},
		{"2026-12-24T18:00:00Z", false, "Christmas Eve closes at 1 PM"},
		{"2026-12-25T16:00:00Z", false, "Christmas"},
		{"2026-12-26T16:00:00Z", false, "Saturday"},
		{"2026-07-03T15:00:00Z", false, "July 4 2026 is a Saturday, so Friday is off"},
		{"2027-03-26T15:00:00Z", false, "Good Friday 2027"},
		{"2027-03-25T15:00:00Z", true, "the day before"},
		{"2027-05-31T15:00:00Z", false, "Memorial Day 2027"},
		{"2027-11-26T19:00:00Z", false, "the day after Thanksgiving closes at 1 PM"},
		{"2027-12-31T16:00:00Z", true, "New Year's Day 2028 is a Saturday and is not moved"},
		{"2027-03-14T06:59:00Z", false, "the hour the clocks change"},
	} {
		u, err := time.Parse(time.RFC3339, c.utc)
		if err != nil {
			t.Fatal(err)
		}
		if got := exchangeOpen(u); got != c.open {
			t.Errorf("open at %s is %v: %s", c.utc, got, c.why)
		}
	}
	if s := newYork(time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC)).Format("15:04 MST"); s != "03:00 EDT" {
		t.Errorf("7:00 UTC on the spring change is %s", s)
	}
	if s := newYork(time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)).Format("15:04 MST"); s != "01:00 EST" {
		t.Errorf("6:00 UTC on the fall change is %s", s)
	}
}

func TestDemoIsTheSameEveryTimeAndMarked(t *testing.T) {
	first := Demo("")
	if first != Demo("ERROR: x") || first != Demo(at(5, 1, 2)) {
		t.Error("a new practice does not start the same way")
	}
	body := first
	for range 200 {
		body = Demo(body)
		b, err := read(body)
		if err != nil || !b.demo || len(b.quotes) != len(Stocks) {
			t.Fatalf("step has %v, %v", b, err)
		}
		for id, q := range b.quotes {
			if q.cents < 1000 || len(q.week) != 168 || math.IsNaN(q.change) {
				t.Fatalf("%s is %+v", id, q)
			}
		}
	}
}

func TestPictures(t *testing.T) {
	for name, body := range map[string]string{
		"none": "", "trouble": "ERROR: GET x: 503", "flat": at(5, 5, 5, 5), "one point": at(5, 5),
		"no week": at(5), "demo": Demo(""),
	} {
		for _, game := range []string{"", Buy("", body, "0", "1"), "{broken"} {
			for fn, size := range map[string][2]int{"Chart": {chartW, chartH}, "Spark": {sparkW, sparkH}} {
				args := []string{body, "0"}
				if fn == "Chart" {
					args = append(args, game)
				}
				v, err := call(fn, texts(args...))
				if err != nil || v.Kind != packrt.KindImage {
					t.Fatalf("%s for %s: %v %v", fn, name, v.Kind, err)
				}
				img, err := png.Decode(bytes.NewReader([]byte(v.Text)))
				if err != nil {
					t.Fatalf("%s for %s: %v", fn, name, err)
				}
				if b := img.Bounds(); b.Dx() != size[0] || b.Dy() != size[1] {
					t.Errorf("%s for %s is %v", fn, name, b)
				}
			}
		}
	}
}

// Every function takes anything a page can pass it without a panic.
func TestOddArguments(t *testing.T) {
	odd := []string{"", " ", "ERROR: no", "{", "[]", "null", "[null]", "-1", "8", "99999999999999999999", at(1e308), at(0.001), `{"cash":-5,"held":{"apple-xstock":{"n":-2,"cost":7}}}`, Demo("")}
	for _, f := range functions {
		for _, a := range odd {
			for _, b := range odd {
				args := []string{a, b, "0", b}[:f.arity()]
				if v, err := call(f.name, texts(args...)); err != nil || v.Kind == packrt.KindText && strings.Contains(v.Text, "NaN") {
					t.Fatalf("%s%q: %q, %v", f.name, args, v.Text, err)
				}
			}
		}
	}
}

// net:Get's error names the address before the status, so a 429 in an
// address is not a 429.
func TestOnlyTheStatusIsTooManyCalls(t *testing.T) {
	for body, busy := range map[string]bool{
		"ERROR: GET https://x.test/a: 429 Too Many Requests":             true,
		"ERROR: GET http://127.0.0.1:42917/: 503 Service Unavailable":    false,
		"ERROR: GET https://x.test/?id= 429 : 500 Internal Server Error": false,
		`ERROR: Get "https://x.test:429/": dial tcp: connection refused`: false,
		"ERROR:": false,
	} {
		if _, err := read(body); strings.Contains(err.Error(), "too many calls") != busy {
			t.Errorf("%s reads as %v", body, err)
		}
	}
}

func TestTheReasonFitsWithoutTheAddress(t *testing.T) {
	long := "https://api.coingecko.com/api/v3/coins/markets?ids=" + strings.Repeat("apple-xstock,", 20)
	for body, want := range map[string]string{
		"ERROR: GET " + long + ": 503 Service Unavailable":     "Couldn't get prices: 503 Service Unavailable",
		`ERROR: Get "` + long + `": dns error: no such host`:   "Couldn't get prices: dns error: no such host",
		`ERROR: Get "` + long + `": context deadline exceeded`: "Couldn't get prices: context deadline exceeded",
		"ERROR: something else":                                "Couldn't get prices: something else",
	} {
		if _, err := read(body); err.Error() != want {
			t.Errorf("%q, want %q", err, want)
		}
	}
}

func TestCheckCountsArguments(t *testing.T) {
	if err := check("Buy", make([]pure.Arg, 3)); err == nil || !strings.Contains(err.Error(), "game, prices, pick, shares") {
		t.Errorf("Buy with 3 arguments: %v", err)
	}
	if err := check("Trade", nil); err == nil || !strings.Contains(err.Error(), "stocks provides: Status") {
		t.Errorf("an unknown function: %v", err)
	}
	if err := check("NewGame", nil); err != nil {
		t.Error(err)
	}
}

func BenchmarkRefresh(b *testing.B) {
	body := Demo("")
	for b.Loop() {
		last.body = ""
		if _, err := call("Chart", texts(body, "0", "")); err != nil {
			b.Fatal(err)
		}
	}
}

// adler is hash/adler32's sum on every length around its block's, and on
// the bytes that fill its lanes most.
func TestAdlerIsAdler32(t *testing.T) {
	full := bytes.Repeat([]byte{0xff}, 600_000)
	mixed := make([]byte, 1000)
	for i := range mixed {
		mixed[i] = byte(i * i >> 3)
	}
	if got, want := adler(full), adler32.Checksum(full); got != want {
		t.Errorf("all ones: %08x, want %08x", got, want)
	}
	for n := range mixed {
		if got, want := adler(mixed[:n]), adler32.Checksum(mixed[:n]); got != want {
			t.Fatalf("%d bytes: %08x, want %08x", n, got, want)
		}
	}
}
