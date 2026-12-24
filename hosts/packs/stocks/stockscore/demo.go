package stockscore

import (
	"encoding/json"
	"math"
	"time"
)

// demoStart is when the made-up prices begin. It is a date no one can
// take for a current price.
var demoStart = time.Date(2000, time.January, 3, 12, 0, 0, 0, time.UTC)

// Demo is an answer of made-up prices in the service's own form, marked
// as made up. Each call on its own last answer moves on six hours; on
// anything else it starts again. The same step always gives the same
// prices.
func Demo(body string) string {
	step := 0
	if b, err := read(body); err == nil && b.demo {
		step = int(b.newest().Sub(demoStart)/time.Hour) + 6
	}
	out := make([]wire, len(Stocks))
	for i, s := range Stocks {
		at := func(hour int) float64 {
			h, k := float64(hour), float64(i+1)
			wave := 0.09*math.Sin(h/(17+3*k)+k) + 0.05*math.Sin(h/(7+k)+2*k) + 0.015*math.Sin(h/1.7+k*k)
			return math.Round(100*(60+45*k)*(1+wave)) / 100
		}
		w := wire{ID: s.ID, Updated: demoStart.Add(time.Duration(step) * time.Hour), Demo: true}
		for h := step - 167; h <= step; h++ {
			w.Spark.Price = append(w.Spark.Price, at(h))
		}
		now, before := at(step), at(step-24)
		change := (now/before - 1) * 100
		w.Price, w.Change = &now, &change
		out[i] = w
	}
	b, _ := json.Marshal(out) // finite numbers and plain strings only
	return string(b)
}
