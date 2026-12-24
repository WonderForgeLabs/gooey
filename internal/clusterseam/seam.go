// Package clusterseam lets a test count what render.EachClusterFrom segments.
package clusterseam

// Segmented, when set, is told how many runes each render.EachClusterFrom
// call hands to the segmenter. It is nil outside a test.
//
// A count replaces a timing ratio, which went red on loaded CI runners with
// nothing broken (#620, #679). It sees ONLY the runes that go through
// EachClusterFrom. A walk that does not segment is invisible to it: the scan
// for the start of a run of flags, LongClusterStart's scan of one cluster, or
// a sum of widths with render.StringWidth. Such a walk can be O(len(value))
// while the counts stay equal, and no test times a repaint now.
var Segmented func(runes int)
