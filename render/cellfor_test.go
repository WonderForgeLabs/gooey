package render

import "testing"

func TestCellForKeepsTheWholeCluster(t *testing.T) {
	st := Style{Bold: true}
	for _, tc := range []struct {
		cluster string
		want    Cell
	}{
		{"a", Cell{Rune: 'a', Style: st}},
		{"世", Cell{Rune: '世', Style: st}},
		{"e\u0301", Cell{Rune: 'e', Cluster: "e\u0301", Style: st}},
		{"\u26a0\ufe0f", Cell{Rune: '\u26a0', Cluster: "\u26a0\ufe0f", Style: st}},
		{"\xff", Cell{Rune: '\ufffd', Style: st}},
	} {
		if got := CellFor(tc.cluster, st); got != tc.want {
			t.Errorf("CellFor(%q) = %+v, want %+v", tc.cluster, got, tc.want)
		}
	}
}
