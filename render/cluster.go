package render

import (
	"unicode"

	"github.com/WonderForgeLabs/gooey/internal/clusterseam"
)

// Clusters of a PART of a value.
//
// EachCluster segments a string from its start. A component that shows a
// window onto a long value, and repaints on each key, cannot afford that. The
// functions here answer about runes[from:to] or about one index, at a cost
// that follows the part and not the value.
//
// They segment and nothing else. Which part to show is the component's
// policy; components/textbox.go has one. The record is
// docs/specs/2026-12-24-cluster-windowing.md.

// ClusterSlack is how many runes before the part EachClusterFrom starts.
//
// A cluster boundary is local: segmentation that starts inside a cluster is
// right from the NEXT boundary on, and only its first cluster is a fragment.
// So a walk that starts early and drops its first cluster reports true
// boundaries. The widest common cluster, a family of four, is seven runes.
//
// A cluster longer than this is the residual: the walk can start inside it.
// ClusterStart and ClusterEnd look further for that reason. A run of regional
// indicators is the exception to "local", and EachClusterFrom handles it.
const ClusterSlack = 64

// ClusterReach is how many runes a walk for cols columns may need, when each
// cluster takes at least one column.
//
// widest is the longest WHOLE cluster that the walk has seen, 0 for none. It
// is measured and not assumed: a fixed ClusterSlack per cluster stops short in
// a value whose clusters are longer. A value that is one cluster reports no
// whole one, so the reach stays small and the walk still ends.
//
// The last ClusterSlack is the margin for the end of the part, where the last
// cluster can be cut.
func ClusterReach(cols, widest int) int {
	return (cols+1)*max(widest, ClusterSlack) + ClusterSlack
}

// EachClusterFrom calls fn for each cluster that starts in runes[from:to],
// with its start index, its length in runes and its width in columns, until fn
// returns false. A cluster that starts before from is not reported.
//
// from should be a cluster boundary. The LAST cluster can be cut by to: a
// caller that needs it whole asks for more runes than it uses.
//
// The width of a combining mark with nothing before it is 0. Buffer.SetString
// gives it one column all the same, and so should a caller that draws.
func EachClusterFrom(runes []rune, from, to int, fn func(at, n, w int) bool) {
	if from < 0 {
		from = 0
	}
	if to > len(runes) {
		to = len(runes)
	}
	if from >= to {
		return
	}
	lo := from - ClusterSlack
	if lo < 0 {
		lo = 0
	}
	// Two regional indicators are one flag, so a boundary in a run of them
	// depends on how many there are before it, back to the start of the run
	// (UAX #29 GB12, GB13). No fixed lookback finds that. Any EVEN offset in
	// the run is a boundary, so go back to the nearest one: from the start of
	// the run, the segmented part would be as long as the run. The scan for
	// that start compares runes and segments nothing.
	if lo > 0 && regionalIndicator(runes[lo]) {
		runStart := lo
		for runStart > 0 && regionalIndicator(runes[runStart-1]) {
			runStart--
		}
		lo -= (lo - runStart) % 2
	}
	if clusterseam.Segmented != nil {
		clusterseam.Segmented(to - lo)
	}
	idx := lo
	first := true
	EachCluster(string(runes[lo:to]), func(cluster string, _, _, w int) bool {
		n := len([]rune(cluster))
		at := idx
		idx += n
		// The fragment, and what is still left of from.
		if (first && lo > 0) || at+n <= from {
			first = false
			return true
		}
		first = false
		return fn(at, n, w)
	})
}

func regionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// ClusterEnd is the first cluster boundary after i.
func ClusterEnd(runes []rune, i int) int {
	if i < 0 {
		return 0
	}
	if i >= len(runes) {
		return len(runes)
	}
	// An end found INSIDE the span is the only one to trust: a cluster that
	// ends exactly at to can be cut there. So the span grows until it holds
	// one, or until ClusterReach says that no cluster is to be found.
	at, _ := ClusterStart(runes, i)
	end := i + 1
	for span := ClusterSlack; ; span *= 2 {
		to := at + span
		found, widest, prev := false, 0, 0
		EachClusterFrom(runes, at, to, func(a, n, _ int) bool {
			widest, prev = max(widest, prev), n
			if i >= a && i < a+n {
				end, found = a+n, a+n < to
				return false
			}
			return true
		})
		if found || to >= len(runes) || span >= ClusterReach(1, widest) {
			return end
		}
	}
}

// ClusterStart is where the cluster that contains i starts. known is false
// for a cluster too long to walk; start is then an index inside it, often i
// itself. LongClusterStart answers for those.
func ClusterStart(runes []rune, i int) (start int, known bool) {
	if i <= 0 || i >= len(runes) {
		return i, true
	}
	// The first cluster that a walk reports starts at its origin, and is a
	// fragment if the origin is inside one. So an answer counts only when it
	// is to the right of the origin; else the lookback doubles. It stops at
	// ClusterReach: a value that is one cluster must not turn a lookup into a
	// walk of the value.
	at := i
	for back := ClusterSlack; ; back *= 2 {
		// EachClusterFrom starts ClusterSlack before from, and that origin
		// is what has to move.
		from := max(i-back+ClusterSlack, 0)
		origin := max(from-ClusterSlack, 0)
		at = i
		found := false
		widest, prev := 0, 0
		EachClusterFrom(runes, from, i+1, func(a, n, _ int) bool {
			widest, prev = max(widest, prev), n
			if i >= a && i < a+n {
				at, found = a, true
				return false
			}
			return true
		})
		// found is needed: a span that is one fragment reports nothing, and at
		// is then still i, which is right of the origin. Without found, the
		// loop never retries.
		//
		// at > origin is a guard. found implies it today: the dropped first
		// cluster starts at the origin, or one rune before it in a run of
		// flags, and reaches past the origin.
		if (found && at > origin) || origin == 0 {
			return at, true
		}
		if back >= ClusterReach(1, widest) {
			return at, false
		}
	}
}

// LongClusterStart is where the cluster that ends at end starts, for a
// cluster too long for ClusterStart. ok is false when the start is not known.
//
// IT IS O(THE CLUSTER), and it copies nothing for the marks that make a
// cluster long. A bound is not possible: any bound is a cluster length at
// which a caret leaves the screen again (#555).
//
// A run of conjoining jamo is not followed. The scan stops inside it, and
// ClusterStart then finds no boundary.
//
// A LONG ZWJ CHAIN CAN COME OUT A FEW COLUMNS SHORT. EachClusterFrom's restart
// inside "👨 ZWJ 👨 ZWJ …" reports a boundary after a ZWJ that is not one, so
// the caller's end can be wrong before this function is asked.
func LongClusterStart(runes []rune, end int) (start int, ok bool) {
	// base is the rune that the extending runes at or before i follow.
	base := func(i int) int {
		for i > 0 && extends(runes[i]) {
			i--
		}
		return i
	}
	i := base(max(end-1, 0))
	for i > 0 && runes[i-1] == zwj {
		// A ZWJ joins only two pictographs, and only some runes may stand
		// between the first one and the ZWJ. The segmenter knows which, so
		// it gets the runes themselves and not a summary of them.
		b := base(i - 1)
		if !oneCluster(runes[b : i+1]...) {
			break
		}
		i = b
	}
	// A control character takes no marks, so the run is a cluster itself.
	if i+1 < end && !oneCluster(runes[i], runes[i+1]) {
		return i + 1, true
	}
	return ClusterStart(runes, i)
}

const zwj = 0x200D

// extends reports whether r joins the cluster in front of it. The
// categories answer for the marks a long cluster is made of, and the
// segmenter answers for the rest: some spacing marks extend and some do
// not, and emoji modifiers and tags do without being marks.
func extends(r rune) bool {
	return r == zwj || unicode.In(r, unicode.Mn, unicode.Me) ||
		r > unicode.MaxASCII && oneCluster('a', r)
}

// oneCluster reports whether rs segment as a single cluster.
func oneCluster(rs ...rune) bool {
	n := 0
	EachCluster(string(rs), func(string, int, int, int) bool {
		n++
		return n < 2
	})
	return n == 1
}
