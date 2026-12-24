package render

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/internal/clusterseam"
)

type span struct{ at, n, w int }

// allClusters is the slow, obvious answer: it segments the value from its
// start, so it shares no shortcut with the functions under test.
func allClusters(runes []rune) (out []span) {
	at := 0
	EachCluster(string(runes), func(c string, _, _, w int) bool {
		n := len([]rune(c))
		out = append(out, span{at, n, w})
		at += n
		return true
	})
	return out
}

// clusterValues are the shapes whose runes, rune widths and columns disagree.
// Those longer than ClusterSlack are the ones that make a walk start inside
// the value.
var clusterValues = map[string]string{
	"ascii":           strings.Repeat("abcdefghij", 20),
	"cjk":             strings.Repeat("世界", 60),
	"accents":         strings.Repeat("e\u0301", 80),
	"emoji selectors": strings.Repeat("\u26a0\ufe0f", 60),
	"families":        strings.Repeat("👨‍👩‍👧‍👦", 20),
	"flags":           strings.Repeat("🇺🇸", 60),
	"an odd flag run": "a" + strings.Repeat("🇺🇸", 50) + "🇬b",
	"two flag runs":   strings.Repeat("🇺🇸", 40) + "x" + strings.Repeat("🇬🇧", 40),
	"opens on a mark": "\u0301abc" + strings.Repeat("e\u0301", 40),
	"long clusters":   strings.Repeat("a"+strings.Repeat("\u0301", 100), 4),
	"mixed":           strings.Repeat("ab👨‍👩‍👧世\u26a0\ufe0f🇺🇸e\u0301", 12),
	"empty":           "",
}

func TestAWalkFromAnyBoundaryReportsTheValuesOwnClusters(t *testing.T) {
	for name, v := range clusterValues {
		t.Run(name, func(t *testing.T) {
			runes := []rune(v)
			all := allClusters(runes)
			for k, c := range all {
				i := k
				EachClusterFrom(runes, c.at, len(runes), func(at, n, w int) bool {
					if i >= len(all) || (span{at, n, w}) != all[i] {
						t.Fatalf("a walk from rune %d reports {%d %d %d} as cluster %d of %d",
							c.at, at, n, w, i, len(all))
					}
					i++
					return true
				})
				if i != len(all) {
					t.Fatalf("a walk from rune %d stopped at cluster %d of %d", c.at, i, len(all))
				}
			}
		})
	}
}

func TestClusterStartAndEndAnswerForEveryRune(t *testing.T) {
	for name, v := range clusterValues {
		t.Run(name, func(t *testing.T) {
			runes := []rune(v)
			for _, c := range allClusters(runes) {
				for i := c.at; i < c.at+c.n; i++ {
					if got, known := ClusterStart(runes, i); got != c.at || !known {
						t.Errorf("ClusterStart(%d) = %d, %v, want %d", i, got, known, c.at)
					}
					if got := ClusterEnd(runes, i); got != c.at+c.n {
						t.Errorf("ClusterEnd(%d) = %d, want %d", i, got, c.at+c.n)
					}
				}
			}
			n := len(runes)
			if got, _ := ClusterStart(runes, n); got != n {
				t.Errorf("ClusterStart at the end = %d, want %d", got, n)
			}
			if got := ClusterEnd(runes, n+1); got != n {
				t.Errorf("ClusterEnd past the end = %d, want %d", got, n)
			}
			if got := ClusterEnd(runes, -1); got != 0 {
				t.Errorf("ClusterEnd(-1) = %d, want 0", got)
			}
		})
	}
}

// TestOnlyTheLongScanFindsAnOverlongCluster: ClusterStart gives up and says
// so, and LongClusterStart answers.
func TestOnlyTheLongScanFindsAnOverlongCluster(t *testing.T) {
	for name, cluster := range map[string]string{
		"marks":        "a" + strings.Repeat("\u0301", 5000),
		"joined emoji": strings.Repeat("👨\u200d", 1000) + "👨",
	} {
		t.Run(name, func(t *testing.T) {
			runes := []rune("xyz" + cluster)
			if got, known := ClusterStart(runes, len(runes)-1); known {
				t.Errorf("ClusterStart says it knows the start, %d", got)
			}
			if got, ok := LongClusterStart(runes, len(runes)); got != 3 || !ok {
				t.Errorf("LongClusterStart = %d, %v, want 3", got, ok)
			}
		})
	}
	t.Run("jamo are not followed", func(t *testing.T) {
		if got, ok := LongClusterStart([]rune("x"+strings.Repeat("\u1100", 5000)), 5001); ok {
			t.Errorf("LongClusterStart = %d and says that it is known", got)
		}
	})
}

// TestALookupSegmentsAPartAndNotTheValue is the cost these functions are for.
// It counts runes, because a timing ratio follows the load of the machine.
func TestALookupSegmentsAPartAndNotTheValue(t *testing.T) {
	const most = 2000
	for name, v := range map[string]string{
		"ascii":       strings.Repeat("a", 100_000),
		"flags":       strings.Repeat("🇺🇸", 50_000),
		"one cluster": "a" + strings.Repeat("\u0301", 100_000),
	} {
		t.Run(name, func(t *testing.T) {
			runes := []rune(v)
			walked := 0
			clusterseam.Segmented = func(n int) { walked += n }
			defer func() { clusterseam.Segmented = nil }()
			ClusterStart(runes, len(runes)/2+1)
			ClusterEnd(runes, len(runes)/2+1)
			if walked == 0 || walked > most {
				t.Errorf("two lookups segmented %d of %d runes, want at most %d",
					walked, len(runes), most)
			}
		})
	}
}
