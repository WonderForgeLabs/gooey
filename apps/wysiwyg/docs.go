package main

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/WonderForgeLabs/gooey/render"
)

// The platform-documentation tab: the repo's own docs/ tree, inside the
// editor. Issue #288, a sub-issue of the editor epic #240.
//
// # Why this is an fs.FS and not a directory path
//
// It is the seam the whole framework is built on — os.DirFS plus a
// watcher in dev, embed.FS in release, one code path either way — and
// the pane taking an fs.FS is what lets the tests below hand it a
// fstest.MapFS instead of depending on the repo they run inside.
//
// # What embedding would actually cost, which is not what #288 assumed
//
// #288 framed "does the shipped editor embed docs/?" as a binary-size
// decision. Size is the smaller half. `go:embed` CANNOT REACH OUTSIDE THE
// PACKAGE DIRECTORY — no `..` in a pattern, no symlink following — and
// docs/ sits three levels above apps/wysiwyg. So embedding is not a
// one-line switch here at all; it needs a package at the repo root that
// embeds the tree and exports the FS, which every consumer then imports.
//
// That is a real design decision with a real cost, and it is exactly the
// kind of thing the cheap version exists to defer. Nothing below assumes
// either answer: swap what docsFS returns and the pane does not change.

// DocsDirName is the directory the docs tree lives in, at the repo root.
const DocsDirName = "docs"

// DocsSentinel is a page THIS docs tree is known to contain, and finding
// it is what lets docsFS claim it found the right directory rather than
// a directory with the right name.
//
// The review of PR #426 caught the difference. The walk below is bounded
// in DEPTH, and the comment used to claim that bound stopped it wandering
// into somebody else's docs/ — but depth is not identity. An installed
// binary at ~/bin/wysiwyg probes ~/bin/docs and then ~/docs, which plenty
// of people have; under `go run` the executable is in /tmp/go-buildNNN/
// b001/exe, so the fourth parent probe is /tmp/docs. Either would have
// been adopted and its contents listed as the platform documentation.
const DocsSentinel = "architecture.md"

// docsFS is the documentation tree, or nil when it cannot be found.
//
// NIL IS A LEGAL ANSWER and not a failure to handle. The editor is
// routinely run from a release directory with no docs/ beside it, and an
// editor that refused to start because its help was missing would be
// worse than one whose help pane says so. docsPages turns nil into an
// empty list and the pane says what happened.
//
// It walks UP rather than guessing one path, because the editor is run
// from three places that are all correct: the repo root (go run
// ./apps/wysiwyg), the package directory (go test ./apps/wysiwyg), and
// wherever the built binary sits. The walk is bounded in depth — a fixed
// number of parents, not "until /" — and a candidate is accepted only if
// it holds DocsSentinel, which is the half that makes it the RIGHT tree
// rather than merely a nearby one.
func docsFS() fs.FS {
	// Two starting points, and they are the working directory and the
	// executable's directory rather than editorFS's answer. An earlier
	// comment here said it followed "whatever editorFS resolved", which
	// described code that was never written: editorFS (main.go) falls
	// back to the executable directory only when -page is absent,
	// whereas this always tries both. Close, but not the same, and the
	// review of PR #426 was right that a comment describing a different
	// resolution is worse than none.
	starts := []string{"."}
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	for _, start := range starts {
		dir := start
		for i := 0; i < 4; i++ {
			cand := filepath.Join(dir, DocsDirName)
			if isDocsTree(cand) {
				return os.DirFS(cand)
			}
			dir = filepath.Join(dir, "..")
		}
	}
	return nil
}

// isDocsTree reports whether cand is a directory that looks like THIS
// repo's docs tree, by the presence of DocsSentinel inside it.
func isDocsTree(cand string) bool {
	if st, err := os.Stat(cand); err != nil || !st.IsDir() {
		return false
	}
	st, err := os.Stat(filepath.Join(cand, DocsSentinel))
	return err == nil && !st.IsDir()
}

// docPage is one page in the tree: the path to read it by, and the label
// the list shows.
type docPage struct {
	Path  string // slash-separated, relative to the docs FS root
	Label string
}

// docsPages lists the markdown under fsys, depth-first in path order.
//
// SORTED BY PATH, which is a plain BYTE comparison and not a tree order.
// What it buys is that everything under one directory arrives together —
// learn/ pages consecutive, specs/ pages consecutive — which is what
// makes a flat list readable without a tree widget.
//
// What it does NOT do is float the top-level pages to the front, and an
// earlier version of this comment said it did, on the reasoning that a
// shorter path sorts before a longer one sharing its prefix. There is no
// shared prefix between `markup-reference.md` and `learn/…`: `l` sorts
// before `m`, so in this repo's own docs tree the top-level pages land
// at 0, 1, 2 and 34, with the whole of learn/ between them. The
// fstest.MapFS fixture happened to agree with the wrong claim because
// its top-level names all sort before its directory names, which is
// exactly how a comment survives being false — the test that would have
// caught it was built from the same misunderstanding.
//
// A nil FS gives an empty list rather than an error. See docsFS.
//
// IT RETURNS WHAT IT COULD NOT READ, and that second value is a fix from
// the review of PR #426 rather than decoration. Continuing the walk past
// an unreadable subtree is right — one bad directory must not cost the
// user every page in the others — but the previous version also
// discarded the FACT that it had skipped something, along with
// WalkDir's own return. A docs/ whose permissions changed then produced
// a short list, or an empty one, with no signal anywhere: the pane told
// the reader the tree did not exist when it existed and could not be
// read. Those are different problems with different fixes.
func docsPages(fsys fs.FS) (pages []docPage, skipped int) {
	if fsys == nil {
		return nil, 0
	}
	// WalkDir'S OWN RETURN IS DISCARDED, and it is discarded rather than
	// counted because it is always nil. A trailing `if err != nil {
	// skipped++ }` stood here until the review of #426, arguing that a
	// root failure reaches the walker but never the callback. io/fs does
	// the opposite: a failed Stat on the root calls fn(root, nil, err),
	// so the callback DOES see it, counts it, and returns nil; a failed
	// ReadDir calls fn a second time with a non-nil d, which returns
	// SkipDir, which walkDir converts to nil. The callback returns only
	// nil or SkipDir and both are swallowed.
	//
	// So the branch could not fire, and its comment was the worse half:
	// a reader who trusted it would believe root failures arrive by a
	// second road and would not think to test the first.
	// TestAnUnreadableRootIsCountedOnce takes that road.
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			skipped++
			// A directory that cannot be read is skipped rather than
			// abandoning the walk: one unreadable subtree must not cost
			// the user every page in the others.
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.EqualFold(path.Ext(p), ".md") {
			return nil
		}
		pages = append(pages, docPage{Path: p, Label: p})
		return nil
	})
	sort.Slice(pages, func(i, j int) bool { return pages[i].Path < pages[j].Path })
	return pages, skipped
}

// docsBodyMaxLines bounds what the docs pane hands to its <Text>.
//
// Layout is UNCONDITIONAL: Composer measures and arranges every frame
// whether anything is damaged or not, so a <Text> holding a whole
// markdown file is re-measured every frame for as long as the tab is
// open. The repo's own pages run to about 1700 lines.
//
// The number is not a display limit — the pane already shows only what
// fits, because every component is clipped to its bounds (#409) — it is
// a MEASURE limit, and the two differ only in cost. It is set far above
// any terminal's height on purpose: a bound a real window could reach
// would be a feature ("the page stops here") rather than an
// optimisation, and this is meant to be invisible.
//
// The real fix is a pane-local viewport that measures only what it
// shows: issue #67, docs/specs/2026-08-23-scrolling.md. Delete this when
// that lands.
const docsBodyMaxLines = 400

// docsBodyMaxBytes bounds the same cost in the units that actually pay
// it, and it exists because the line cap alone does not.
//
// What StringWidth walks is BYTES, not lines. markup-reference.md
// averages about 80 bytes a line, so a page clamped to 400 lines still
// hands ~32 KB through the measure on every frame while nine rows are
// visible. And the line cap is defeated outright by line LENGTH: it
// counts newlines, so a page written one long line per paragraph —
// docs/demos.md is exactly that shape — passes proportionally more work
// through for the same line count.
//
// 32 KB is chosen to sit just above the largest page the repo actually
// ships, so nothing in tree is truncated by it today: it is the bound
// tracking its stated cost, not a new display limit. Same deletion note
// as above — issue #67 removes the need for both.
// Added in review of #426.
const docsBodyMaxBytes = 32 << 10

// clampLines returns at most n lines of s, with a marker where it cut.
//
// The marker is not decoration. Without it a reader who reaches the
// bottom of a long page cannot tell a truncated pane from a short file —
// the failure docBody's own comment refuses to ship elsewhere — and it
// would be worse here, because this cut is invisible even to someone
// scrolling, there being nothing to scroll with.
//
// WHICH MAKES A SPURIOUS MARKER THE WORSE FAILURE, and it is the one
// this function shipped. The marker is a CLAIM that content was cut, so
// a page of exactly n lines that gets it anyway sends the reader hunting
// for text that does not exist — the inverse of the confusion the marker
// exists to prevent. Two bugs, one line apart, both found in review of
// #426:
//
//   - the loop broke on the nth '\n' without asking whether anything
//     FOLLOWED it, so clampLines("x\nx\nx\n", 3) came back marked and
//     one newline short;
//   - cut doubled as an index and as a found-flag, so a string whose
//     first byte is a newline — cut == 0, legitimately — was returned
//     unclamped. Unreachable at n = 400 and the same defect regardless,
//     which is why it now gets its own bool rather than a sentinel that
//     collides with a real answer.
func clampLines(s string, n int) string {
	if n <= 0 {
		return s
	}
	cut, lines, found := 0, 0, false
	// RANGED OVER RUNES, not indexed over bytes, and that is what makes
	// the byte bound safe to apply: `i` is always a rune boundary here,
	// so cutting at one cannot split a multi-byte character the way a
	// bare s[:docsBodyMaxBytes] would.
	for i, r := range s {
		// THE BYTE BOUND, in the same pass. The line cap counts newlines
		// and the cost counts bytes, so a page written one long line per
		// paragraph — docs/demos.md's shape — passes the line cap
		// untouched while handing proportionally more work to
		// StringWidth on every frame. Checked first so a file with no
		// newlines at all is still bounded; the line cap alone let that
		// case through entirely.
		if i >= docsBodyMaxBytes {
			cut, found = i, true
			break
		}
		if r != '\n' {
			continue
		}
		lines++
		if lines == n {
			cut, found = i, true
			break
		}
	}
	// Nothing after the nth newline is nothing cut, and the whole string
	// is the answer — trailing newline included.
	if !found || cut+1 >= len(s) {
		return s
	}
	return s[:cut] + "\n\n\u2026 this page continues past what the pane measures " +
		"(see issue #67 for the viewport that will make the rest reachable)."
}

// docBody reads one page, returning the read error AS THE BODY.
//
// Deliberate: the pane has one string to show, and a reader who selects
// a page that has since been deleted is better served by the error in
// the place the text would be than by an empty pane that looks like a
// page with nothing in it. The two are indistinguishable otherwise,
// which is the failure this avoids rather than a nicety.
func docBody(fsys fs.FS, p string) string {
	if fsys == nil {
		return "No docs/ directory was found beside the editor."
	}
	b, err := fs.ReadFile(fsys, p)
	if err != nil {
		return "cannot read " + p + ": " + err.Error()
	}
	return expandControls(string(b))
}

// docsTabWidth is where an expanded TAB lands. Eight is the terminal's
// own default stop, so an indented code block reads here the way it
// reads in a pager.
const docsTabWidth = 8

// expandControls makes arbitrary file bytes safe to put in a cell.
//
// THIS WAS THE FIRST FEATURE IN THE TREE THAT PIPED A FILE INTO THE CELL
// PLANE, and the plane did not sanitize then: a TAB was stored in a cell
// as an ordinary rune and flushed verbatim. So a tab-indented Go block in
// docs/learn/01-first-app.md reached the terminal as a real TAB, the
// terminal advanced its cursor to the next 8-column stop, and the rest
// of the line drew OUTSIDE the pane's rect.
//
// The plane now draws every control as a one-column placeholder
// (render/controls.go, #672), so nothing reaches the terminal — but a
// TAB would show as ␉ and every CRLF line would end in ␍. This function
// is what turns them into the tab stop and the nothing a page means.
//
// The clip added by #409 bounds the cell plane, not the hardware cursor
// — the distinction wysiwyg.gooey's own comment spends a paragraph
// making, one level lower than it was aimed.
//
// And the damage model made it permanent rather than a smear: the
// buffer believes those far columns were never written, so the
// diff-based flush considers them clean and nothing repaints them until
// something else dirties the row.
//
// EVERY C0 CONTROL, not only TAB, because the same hole admits whatever
// a future page picks up and a stray \x1b would be an escape sequence
// rather than text. \n survives — it is the line separator everything
// downstream splits on. \r is dropped rather than substituted so a CRLF
// checkout does not grow a visible mark per line.
//
// Found in review of #426.
func expandControls(s string) string {
	if !strings.ContainsFunc(s, isPaneControl) {
		return s // the common case: no controls, no copy
	}
	var sb strings.Builder
	sb.Grow(len(s))
	col := 0
	for _, r := range s {
		switch {
		case r == '\n':
			sb.WriteRune(r)
			col = 0
		case r == '\t':
			// To the NEXT stop, which is what a tab means. A fixed run
			// of spaces would drift every stop after the first.
			n := docsTabWidth - col%docsTabWidth
			sb.WriteString(strings.Repeat(" ", n))
			col += n
		case r == '\r':
			// CRLF is ordinary in a checked-out tree and means nothing
			// to a pane that splits on \n.
		case isPaneControl(r):
			sb.WriteRune('�')
			col++
		default:
			sb.WriteRune(r)
			// COLUMNS, not runes. The tab stop is a column position, and
			// counting runes would put the stops in the wrong place for
			// any page with a wide glyph in it — the exact rune-versus-
			// column confusion #358 exists to remove.
			col += render.StringWidth(string(r))
		}
	}
	return sb.String()
}

// isPaneControl is the set expandControls rewrites: C0 and DEL, less the
// newline the pane's own line splitting depends on.
func isPaneControl(r rune) bool { return (r < 0x20 && r != '\n') || r == 0x7f }

// setDocsTree is THE ONLY PLACE production code writes the docs tree,
// and that is the point of it (issue #442, from the review of #426).
//
// docsRoot, docList and docsSkipped are three source properties that
// describe ONE thing, and nothing derived the latter two from the first.
// Promoting them to properties made a refresh expressible without making
// it safe: `docsRoot.Set(newTree)` on its own leaves docList holding
// paths from the OLD tree, which docsBody then resolves against the new
// root — a pane listing pages that every one of them renders as
// "cannot read …". The comment that shipped with #426 diagnosed the
// coupling ("that every refresh happens to write all three today is a
// coupling nobody had written down") and left it a convention. This is
// the remedy: one writer, so the invariant is enforceable by inspection
// rather than by everyone remembering it.
//
// THE THREE Set CALLS ARE NOT ATOMIC, and what makes that safe is not
// their order — no order leaves the graph consistent halfway — but that
// nothing evaluates between them. The graph is lazy: a Set marks
// dependents dirty and computes nothing, and the frame that re-evaluates
// docsBody runs on the UI goroutine in App.Run's loop, which this call
// is not re-entrant with. Both pages are read from the NEW tree before
// the first Set, so the only window is between the writes, and nothing
// looks through it.
//
// TestTheDocsTreeHasOneWriter derives the rule from the source rather
// than trusting this paragraph. The tests that write a single property
// directly are deliberate: proving each field's read is OBSERVABLE means
// writing exactly the inconsistent state this function exists to
// prevent, so they are exempted by name there.
func (ed *editor) setDocsTree(fsys fs.FS) {
	pages, skipped := docsPages(fsys)
	ed.docsRoot.Set(fsys)
	ed.docList.Set(pages)
	ed.docsSkipped.Set(skipped)
}
