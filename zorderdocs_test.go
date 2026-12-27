package gooey

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// "Z-order is document order, so declare the overlay LAST" was the
// framework's rule until #437 lifted overlays into a paint layer of their
// own, #439 ranked that layer, and #438 made both paint paths ask one
// function. It survived the code by a wide margin: #443 was filed naming
// ~15 sites still teaching it, and the sweep that closed it found roughly
// thirty-five — because the issue's table was a sample and everyone,
// including the sweep's first pass, searched for the phrasings already in
// it.
//
// This test is the part that does not go stale. It does not hold a list
// of sites and it does not assert the phrase is absent — the phrase is
// legitimately present in a dozen places that quote it in order to bury
// it, and a test demanding its absence would force those to be deleted,
// taking the history with them.
//
// What it asserts is that THE CLAIM IS NEVER MADE UNQUALIFIED. Every line
// stating the rule must carry, within a few lines, either the correction
// that makes it true ("in two layers", a rank, gooey.Overlay) or a marker
// that the sentence is being quoted as history ("used to say",
// "superseded", "no longer"). That is checkable from content alone, so a
// file added next year is covered without anyone remembering this exists.
//
// Deliberately NOT a repo-wide ban on the word "z-order": ordinary
// document order is still the rule for everything that is not lifted, and
// dozens of comments correctly describe the forward pass, the restore
// sweep and later-sibling painting. Only the overlay-hosting rule is the
// one that changed.
// PARALLEL OVER THE FILES, because this is the most expensive test in
// the root package — 11.9s of the package's 26s, measured — and the work
// is embarrassingly parallel: read a file, match it, produce findings.
// Nothing shared is written.
//
// The findings are collected into a slice INDEXED BY FILE and reported
// after the join, not sent to t.Errorf from the workers. Two reasons,
// and the first is correctness: t.Fatalf outside the test's own
// goroutine does not fail the test, it is a bare runtime.Goexit and the
// message is lost. The second is that a test whose failures arrive in
// scheduler order is a test whose output changes between runs for no
// reason anybody can act on.
//
// Raised in review of #458.
func TestNoFileTeachesTheRetiredOverlayRule(t *testing.T) {
	scanForRetiredRule(t, zOrderRule)
}

var zOrderRule = rulePlane{
	states:    statesTheRetiredRule,
	prefilter: prefilterWords,
	quals:     qualifierRes,
	of:        supersededOf,
	plane:     planeZOrder,
	advice:    scanAdvice,
}

// scanAdvice is NAMED rather than written at the call, because
// TestTheScanItselfReportsAFixtureFile drives the same scan and would
// otherwise be pinning a different string from the one the repo sees.
const scanAdvice = "Overlays are lifted out of document order into a paint " +
	"layer (#437) and ranked within it (#439), so declaring " +
	"one last decides nothing. Since #465 that is true of " +
	"HIT-TESTING TOO — naming the hit walk used to earn a line " +
	"an exemption here and no longer does. Either state the " +
	"current rule, or mark the sentence as history; the " +
	"markers this test accepts are in qualifierRes."

// TestNoFileTeachesTheRetiredInputRule is the same guard on the INPUT
// plane, and its absence is what let four live sites survive #465.
//
// The paint rule retired in #437; the input rule — "hit-testing walks
// document order, so a later sibling takes the press" — retired in #465,
// and this file closed the exemption that used to wave such a line
// through WITHOUT adding a pattern for the claim that had just become
// wrong. Removing a hole is not the same as guarding what fell into it:
// component.go's own Overlay doc, this file's qualifierRes comment,
// docs/learn/07-app-chrome.md and components/toast_test.go all still
// taught it, and none was reachable by retiredRule. They were found with
// a grep the suite does not run, which is the definition of unguarded.
//
// SHARES THE EPITAPHS AND NOT THE CORRECTIONS, which is not where this
// started. "Used to say", "superseded", "no longer" bury whichever rule
// stands beside them, so those are one list. The CORRECTION markers are
// not interchangeable, and two of the paint ones exempt the very
// sentence the input guard exists to catch — see qualifierRes, and
// TestThePaintCorrectionDoesNotExemptTheInputClaim, which measures it.
// Raised in review of #478.
func TestNoFileTeachesTheRetiredInputRule(t *testing.T) {
	scanFilesForResidue(t, docFiles(t))
	scanForRetiredRule(t, inputRule)
}

var inputRule = rulePlane{
	states:    statesTheRetiredInputRule,
	prefilter: inputPrefilterWords,
	quals:     inputQualifierRes,
	of:        supersededOfInput,
	plane:     planeInput,
	advice: "FocusManager.HitTest asks overlayOf since #465 — the same " +
		"membership-and-rank rule paint derives its order from — so " +
		"the hit walk is lifted, it does know about the marker, and " +
		"a later ordinary sibling does not take the press from an " +
		"overlay. Either state the current rule, or mark the " +
		"sentence as history; the markers this test accepts are in " +
		"inputQualifierRes — note that a #437/#439 citation or the " +
		"bare word \"lifted\" is NOT one of them, because a paint " +
		"correction says nothing about the hit walk and \"is not " +
		"lifted\" would qualify itself.",
}

// The three planes this walk backs, named in the failure so a report
// says which rule it found. The advice string says what to write
// instead and was always per-plane; the FIRST line was not, and read
// "a retired z-order rule" over a Visibility sentence with no z-order
// in it — which sends the reader to the wrong contract before they
// reach the advice. This file's whole thesis is that a message naming
// the wrong rule costs more than no message. Raised in review of #458.
const (
	planeZOrder     = "z-order"
	planeInput      = "hit-walk"
	planeVisibility = "Visibility"
	planeCost       = "hit-walk cost"
)

// rulePlane is one plane's whole configuration, and it is a VALUE
// rather than six positional arguments for the reason scanFilesForResidue
// is a function rather than two argument lists: a pairing spelled out at
// every call site can be got wrong at one of them silently. Measured —
// with the plane passed positionally, swapping planeVisibility for
// planeZOrder at TestNoFileTeachesTheRetiredHiddenWording's call left
// every test in this file green, including the one written to pin the
// plane, because that test spelled the pairing out a second time. Bundled
// so the guard and its pin read the SAME value. Raised in review of #458.
type rulePlane struct {
	states    func(string) bool
	prefilter []string
	quals     []*regexp.Regexp
	of        *regexp.Regexp
	plane     string
	advice    string
}

// scanForRetiredRule is the walk all three guards run, differing only in
// the patterns, the prefilter, the plane's name and the advice in the
// failure.
//
// It was the body of TestNoFileTeachesTheRetiredOverlayRule until #478
// needed a second plane. Copying it would have copied the join, the span
// arithmetic, the superseded-head exemption and the prefilter contract —
// four subtleties this file spent a review each on — into a place where
// only one copy would receive the next fix.
func scanForRetiredRule(t *testing.T, r rulePlane) {
	t.Helper()
	for _, p := range scanFilesForRetiredRule(t, docFiles(t), r) {
		t.Error(p)
	}
}

// scanFilesForRetiredRule takes the file list explicitly so a FIXTURE
// can be handed to the same walk the repo gets. A guard checked only
// against a clean tree is a guard nobody has ever seen fail.
//
// IT RETURNS ITS FINDINGS rather than reporting them, and that is not a
// style choice. The fixture arms need to ask "did the scan find this?",
// and they used to do it by handing the scan a zero-value `testing.T`
// and reading Failed(). That type is not usable as a recorder: a
// `testing.T` outside tRunner has no goroutine to unwind to, so a
// t.Fatalf on an unreadable file is a bare runtime.Goexit — the message
// is lost, the arm's own goroutine dies mid-assertion, and the reader
// sees a test that stopped rather than one that failed. It swallowed an
// infrastructure fault of exactly the kind these fixtures exist to make
// visible.
//
// Findings are data; a fault is a failure. The caller reports the first
// and `t` still Fatals on the second, which is why t stays in the
// signature as a testing.TB.
//
// PARALLEL OVER THE FILES, because between them these two guards are
// the most expensive thing in the root package, and the work is
// embarrassingly parallel: read a file, match it, produce findings.
// Nothing shared is written. What the numbers were when that was
// decided is in retiredRuleProblems, with the warning that comes with
// them.
// The per-file findings land in a slice INDEXED BY FILE and are
// concatenated after the join, so a failing run names its files in tree
// order rather than in scheduler order — a test whose output reshuffles
// between runs is one nobody can diff.
//
// Raised in review of #458, generalised to two planes and turned from
// reporting to returning in review of #478.
func scanFilesForRetiredRule(t testing.TB, files []string, r rulePlane) []string {
	t.Helper()
	found := make([][]string, len(files))
	errs := make([]error, len(files))

	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, f := range files {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			found[i], errs[i] = retiredRuleProblems(f, r)
		}()
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var problems []string
	for _, ps := range found {
		problems = append(problems, ps...)
	}
	return problems
}

// retiredRuleProblems is the per-file half, pure so it can run off the
// test's goroutine: it returns what it found rather than reporting it.
func retiredRuleProblems(f string, r rulePlane) ([]string, error) {
	// Named locally so the walk below, which several rounds have argued
	// line by line, reads as it did when those arguments were made.
	statesIt, prefilter, quals, of := r.states, r.prefilter, r.quals, r.of
	plane, advice := r.plane, r.advice

	var problems []string
	{
		body, err := docText(f)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", f, err)
		}
		// A PREFILTER, because the loop below runs a dozen
		// case-insensitive alternations over every line of every
		// .go/.md/.gooey file in the tree. Raised in review of #458,
		// with a claim that this drops the cost "to near-nothing".
		//
		// IT DOES NOT, and the ORDER of the four attempts is what is
		// worth keeping, so the next person does not repeat them:
		//
		//   - Substring prefiltering helped, but modestly: the loop is
		//     the cost, and this tree's own vocabulary defeats the
		//     filter. Most files pass it.
		//   - Prefiltering with retiredRule ITSELF — the version that
		//     cannot drift out of step with the pattern list — was
		//     WORSE than the inexact filter, scanning the whole tree
		//     with every pattern and then scanning the matches again.
		//   - What actually moved the number was running the files in
		//     PARALLEL, not filtering harder. The filter is still worth
		//     keeping, because it is what makes each worker cheap.
		//   - Reading the tree ONCE (docCorpus) moved it again, and is
		//     the only one of the four that helps the other guards too:
		//     five of them walked and read the same tracked files
		//     independently. It does NOT touch the loop, which is still
		//     the cost — so it is a smaller win than the parallelism and
		//     a real one. Raised in review of #458.
		//
		// NO SECONDS ARE WRITTEN HERE ANY MORE, and that is the fix
		// rather than an omission. This comment carried four timings and
		// two file counts taken on one machine in one week; by review of
		// #458's third round every one of them was wrong — the pair of
		// tests had roughly doubled against a package that had also
		// grown, and "512 of 788 files contain order" had become 437 of
		// 813, which moves the percentage the wrong way while the
		// sentence reads unchanged. A reader cannot tell a stale sample
		// from a regression, which is the one thing a performance note
		// is for. Re-measure instead, in one command:
		//
		//	go test . -run 'TestNoFileTeachesTheRetired(Overlay|Input)Rule' -v
		//
		// THE INPUT PLANE'S FILTER IS MUCH LOOSER THAN THE PAINT ONE'S,
		// which is a property of the words and not of the tree, so it
		// does belong here. inputPrefilterWords holds "hit" and "press",
		// and this is a substring match: "architecture" contains "hit"
		// and "expression" contains "press". Roughly seven files in ten
		// reach the loop on that plane against roughly five in ten on
		// the paint one. Anchoring the words would cut that, and would
		// also silently drop the compound spellings the loop is there to
		// read — so the filter stays inexact and the parallelism, not
		// the filter, is what pays for it. Raised in review of #458.
		//
		// So this stays — and the words it gates on are now a named list
		// that a test CHECKS against every sample retiredRule is pinned
		// with, rather than a hazard written down and hoped for. The
		// comment that used to live here said "KEEP IN STEP WITH
		// retiredRule", which enforced nothing: a pattern needing a word
		// that is not here is skipped for most of the tree, and the
		// negative assertion still passes — a guard switched off by
		// adding to it. That happened immediately: the imperative
		// patterns added in this same review needed "bottom" and
		// "end of", and the new check caught it before they shipped.
		// NORMALIZED THE SAME WAY hitContractProblems normalizes, and
		// for the same measured reason one plane over. prefilterWords
		// carries a MULTI-WORD entry, "end of"; at this repo's 72-column
		// comment width a wrap can fall between those two words, the
		// substring is then absent, and the whole FILE is skipped — not
		// the statement, the file. Two retiredRule patterns need it
		// (`belongs at the (end|bottom) of`, `put it at the (end|bottom)
		// of`), so in a wrapped file only their `bottom` spelling could
		// ever fire.
		//
		// The fix was applied to the input plane in review of #478 and
		// not to this one, which is the shape this file keeps recording:
		// a lesson learned in one place does not protect its sibling.
		// TestAWrappedPrefilterWordStillReachesTheLoop is the arm; the
		// per-pattern fire tests cannot see it, because they hand the
		// patterns single lines and never run the prefilter. Raised in
		// review of #458.
		if !containsAny(prefilterText(body), prefilter) {
			return nil, nil
		}
		lines := strings.Split(body, "\n")
		if declaresItselfSuperseded(lines, of) {
			return nil, nil
		}
		// ONE REPORT PER STATEMENT, and the first version had none.
		//
		// A sentence is found TWICE whenever the line above it does not
		// state the rule on its own: once at that line through the join,
		// and once at the sentence's own line. The first report then
		// names whatever the line above happens to be — a blank line, in
		// the case that found this — so a single stale sentence read as
		// two violations, one of them at a location with nothing on it.
		//
		// Found by pointing a FIXTURE at the scan, on its first run, in
		// both #458's and #478's reviews independently — which is the
		// argument for those fixtures rather than a remark about this
		// line.
		// THE PREFILTER AGAIN, PER LINE, and this is where the cost
		// actually was.
		//
		// The file-level filter above only decides whether to enter this
		// loop; once in, every line and every wrap-join paid the whole
		// pattern list. Measured on this tree: the regex work is ~7.0s
		// single-threaded for the input plane's list over every line the
		// walk reaches, and ~1.3s with this gate — the fold into one
		// alternation that was tried first bought nothing (~7.2s), which
		// is RE2 doing the same total work either way. The saving is not
		// running the patterns, not running them more cleverly.
		//
		// IT IS SAFE BECAUSE IT GATES THE EXACT TEXT the patterns are
		// about to be asked about, with the list
		// the prefilter contract in TestTheRetiredRuleGuardCanActuallyFire
		// (and its input-plane twin) already holds against every sample
		// each pattern is pinned with. The wrapped
		// "end of" hazard the file-level filter has does not arise here
		// for the same reason: a statement split across two lines is
		// asked about as the JOIN, and the join contains the word
		// exactly when the pattern that needs it can match. Raised in
		// review of #458.
		states := func(s string) bool {
			if !containsAny(prefilterText(s), prefilter) {
				return false
			}
			return statesIt(s)
		}
		reported := map[int]bool{}
		for i, line := range lines {
			// The line AND the line joined to its successor. A rule
			// statement wrapped across two comment lines —
			//
			//	// The AdornmentLayer must be declared
			//	// LAST or it paints underneath.
			//
			// — matches no pattern on either line alone, and every
			// pattern in retiredRule is a phrase of five to nine words
			// that a 72-column comment splits routinely. The file
			// recorded a one-line qualifier FLOOR and said nothing about
			// this, so the guard's own account of its limits was missing
			// the larger one. Raised in review of #458.
			//
			// The join is what is TESTED, not the report: the error still
			// names line i, because that is where a reader starts fixing
			// it.
			hit, span := line, i
			if !states(hit) {
				hit = joinWrapped(lines, i)
				if !states(hit) {
					continue
				}
				// The statement OCCUPIES two lines, so the window runs
				// two lines past the second — not two past the first.
				// Without this a wrapped hit silently loses the last
				// line of its own window, and apps/wysiwyg/wysiwyg.gooey
				// proved it immediately: a blank line joined to "THE MENU
				// BAR IS THE LAST CHILD" reported at the blank line, two
				// lines above the "gooey.Overlay, lifted" that qualifies
				// it, while the same sentence matched cleanly one line
				// down. A guard that reports a corrected site because of
				// where its own lookahead started is noise.
				//
				// EXTENDING, NOT MOVING, and the first version moved it.
				// It passed `span` alone and the window was computed
				// either side of that, so a wrapped hit ran [i-1, i+3]
				// — it bought the line below and paid for it with the
				// line ABOVE, which is where a correction most often
				// sits ("…is what this used to say" lands before the
				// quote as readily as after it). Both ends of the
				// statement are passed now. Raised in review of #458.
				span = i + 1
			}
			if qualifiedIn(lines, i, span, quals) {
				continue
			}
			if reported[span] {
				continue
			}
			reported[span] = true
			// ANCHORED ON THE LINE THAT SAYS SOMETHING, and the first
			// repair only covered half of when that is not line i.
			//
			// It tested whether line i was BLANK — so a join that
			// matched because the rule is stated entirely on line i+1,
			// under an ordinary sentence on line i, still reported line
			// i and quoted a sentence containing no violation. That is
			// the same defect the blank-line case was, narrowed to one
			// shape: the anchor was chosen from what line i LOOKS like
			// rather than from which line states the rule.
			//
			// Ask states() instead. i is known not to state it alone
			// whenever span != i (that is what sent us to the join), so
			// the only question is whether span does; if neither does,
			// the statement genuinely spans both and i is where a
			// reader starts fixing it. Raised in review of #458.
			at := i
			if span != i && states(lines[span]) {
				at = span
			}
			problems = append(problems, fmt.Sprintf(
				"%s:%d states a retired %s rule with nothing "+
					"nearby to qualify it:\n\t%s\n%s",
				f, at+1, plane, strings.TrimSpace(lines[at]), advice))
		}
	}
	return problems, nil
}

// prefilterWords is what TestNoFileTeachesTheRetiredOverlayRule requires a
// file to contain before it scans it line by line. It is an inexact, cheap
// filter over ~7MB, and it is the reason the guard runs in ~3s rather than
// ~6s.
//
// It is NOT in docFiles, which only walks and floors — the two sentences
// above said "docFiles" until review of #458 noticed, in a file whose
// whole thesis is that a description outlives its subject.
//
// It is a NAMED LIST because the relationship to retiredRule is a
// contract, not a coincidence: a pattern that needs a word absent here can
// never fire on most of the tree.
// TestTheRetiredRuleGuardCanActuallyFire asserts every sample survives
// this filter, so the two cannot drift apart silently.
var prefilterWords = []string{"order", "last", "bottom", "end of"}

func containsAnyPrefilterWord(low string) bool { return containsAny(low, prefilterWords) }

// prefilterText is the ONE normalisation the prefilter sees, and it is a
// function so that the scan and the loops that pin the scan's contract
// cannot apply different ones.
//
// They did. retiredRuleProblems folded whitespace so the multi-word
// entry "end of" survives a 72-column wrap, and the two contract loops —
// the ones asserting that every sample the patterns catch also survives
// the prefilter — ran the raw lowered line. Today every sample is a
// single line with single spaces, so the two agree and the drift is
// invisible; a sample carrying "end  of" or a wrapped phrase would pass
// the contract check and still be skipped by the production scan, which
// is the exact failure that loop exists to prevent.
//
// unemphasize for the reason the hit-contract prefilter gives at greater
// length: `**end** of` contains neither "end of" nor, after folding,
// anything the entry matches, so a file that emphasises the phrase is
// skipped whole and the vacuity floor does not notice. A single-word
// entry survives emphasis; only a multi-word one is exposed, and this
// list has one. Raised in review of #458.
func prefilterText(s string) string {
	return strings.Join(strings.Fields(unemphasize(strings.ToLower(s))), " ")
}

func containsAny(low string, words []string) bool {
	for _, w := range words {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// inputPrefilterWords is the same contract as prefilterWords, for the
// input plane, and TestTheRetiredInputRuleGuardCanActuallyFire holds it
// to the same check: every sample retiredInputRule is pinned against has
// to survive this filter, or the pattern that catches it can never run.
//
// "marker" is in the list because of ONE sentence — component.go's
// "knows nothing about this marker" — which contains neither "hit" nor
// "input" nor "sibling". That is the whole reason the contract is
// checked rather than asserted: the word was missing from the first
// draft of this list and the guard would have skipped the single most
// important file in the finding.
var inputPrefilterWords = []string{"hit", "input", "sibling", "marker", "press", "click", "routing"}

// retiredRule matches a line ASSERTING the hosting rule. Both halves have
// to be there: "z-order" alone is fine (the forward pass, the restore
// sweep and overlapping Canvas children all legitimately talk about it),
// and "last child" alone is fine (a VStack's last child gets the
// remainder; an ItemsView highlight is the row's last child). It is the
// two together, or the bare equation, that only ever meant the thing that
// stopped being true.
var retiredRule = []*regexp.Regexp{
	// The equation itself, either direction. There is no standalone
	// `document order is z-order` entry: the (tree|document) alternation
	// below matches everything it did and one thing more, so keeping both
	// meant a pattern that could never be the reason a line was caught.
	// Removed in review of #458.
	regexp.MustCompile(`(?i)z-?order is document order`),
	regexp.MustCompile(`(?i)(tree|document) order IS z-?order`),
	// The instruction, in the spellings the repo actually used.
	// ONE INFLECTION-TOLERANT PATTERN replaces the pair that needed a
	// literal `declare ` and an adjacent `declared LAST`. Both missed
	// `declared very last` — an ADVERB between the verb and the word —
	// which is how cmd/toolkit/toolkit.gooey kept the rule through a
	// sweep that corrected three other sites in the same file. A
	// predicate assembled from the phrasings you can see is a sample of
	// the ways the thing can be said, and this is the third time that
	// has been the finding. Raised in review of #458.
	// NOT INSIDE A HYPHENATED COMPOUND, which is the one narrowing this
	// entry needed and the broadest one it can take.
	// apps/wysiwyg/dock.go says
	//
	//	components.clampToExtent, which keep the first-declared and
	//	starve the last
	//
	// about how a HEADER BUDGET is shared between panes — which pane
	// keeps its chevron — and the bare `\bdeclar` matched it with 24
	// characters between "declared" and "last". "first-declared" is a
	// compound ADJECTIVE naming which item survives, the opposite of an
	// instruction to declare something last, and the two cannot be told
	// apart by anything nearer than the hyphen.
	//
	// REQUIRING A Z-ORDER COMPANION was tried first, the way the "last
	// child" entry below took one, and it is measured WRONG here: this
	// entry's own sample list holds `Declare the MenuBar as the LAST
	// child of its container`, a real removed line with no such word in
	// the sentence at all. The instruction form does not need to say
	// what it buys. So the narrowing is the hyphen and nothing more.
	// Raised by merging #456, where the guard first reached that file.
	regexp.MustCompile(`(?i)(^|[^\w-])declar(e|es|ed|ing)\b.{0,40}\bLAST\b`),
	// THE Z-ORDER COMPANION IS REQUIRED, and this entry read
	// `(as|is) the LAST child` alone until review of #478. That is
	// broader than this list's own doc four paragraphs up — "'last
	// child' alone is fine (a VStack's last child gets the remainder)" —
	// and the one live counter-example was WRAPPED, so the join hid it
	// until joinWrapped started collapsing whitespace:
	//
	//	cmd/browser/infopane.gooey — "It is / the last child, so the
	//	VStack hands it the remainder."
	//
	// which is a claim about SIZE. A QUALIFIER WAS THE WRONG FIX and was
	// measured to be: a "remainder" exemption would wave through a line
	// stating the retired rule that also happened to mention one, and a
	// sentence about extent has no business exempting a sentence about
	// order. Narrowing costs nothing — every sample this entry exists
	// for has the companion, because a z-order claim is what the entry
	// IS.
	regexp.MustCompile(`(?i)(as|is) the LAST child\b[^.\n]{0,60}?\b(top|above|over|behind|under|paints?|z-?order)\b`),
	regexp.MustCompile(`(?i)last child of the (root|Grid|page)`),
	regexp.MustCompile(`(?i)last child = top`),
	// WITHOUT the word "child". components/menu_test.go said
	// `bar, // last = on top` twenty-two lines below a header this sweep
	// corrected to say "nothing in this file is asserting z-order".
	// Raised in review of #458.
	regexp.MustCompile(`(?i)last = (on )?top`),
	regexp.MustCompile(`(?i)last-in-document-order`),
	// THE REPO'S OWN PARAPHRASES, added in review of #458 — and the
	// reason they matter is that the sweep missed a site because of
	// them. components/menu_live_test.go said "late in document order:
	// the dropdown paints above the content" ONE LINE ABOVE a line this
	// same change corrected: the flagship instance of the thesis, in a
	// file the sweep had open, invisible because no pattern matched the
	// phrasing. The issue's site table was a sample and so was the first
	// draft of this list.
	regexp.MustCompile(`(?i)(late|last|later) in (the )?document order`),
	regexp.MustCompile(`(?i)document order is paint order`),
	// IMPERATIVE PHRASINGS. No live site matches these today — which is
	// the argument for adding them NOW rather than after the next one
	// lands. Every pattern above was drafted from a phrasing that already
	// existed, which is exactly why the list missed
	// components/menu_live_test.go twice: a predicate assembled from the
	// sites you can see is a sample of the ways the thing can be said.
	// Raised in review of #458.
	regexp.MustCompile(`(?i)must be the last child`),
	regexp.MustCompile(`(?i)belongs at the (end|bottom) of (its|the) (container|markup|page|document)`),
	regexp.MustCompile(`(?i)put it at the (end|bottom) of the (markup|page|document|container)`),
	// "THE ORDER IS THE Z-ORDER", without naming tree or document. Found
	// live in apps/wysiwyg/components/preview/preview.go, where it is
	// TRUE — preview.Overlay is deliberately not a gooey.Overlay — which
	// is precisely why it needed the pattern: the sentence is correct
	// there and would be the retired rule anywhere else, so it has to be
	// caught and then qualified rather than left unmatched. Raised in
	// review of #458.
	regexp.MustCompile(`(?i)the order is the z-?order`),
}

// TestAStrippedCitationBannerIsTrue is finding 9 of the review of #478,
// and the reason it is a TEST rather than a fourth correction is the
// count: the banner in docs/specs/2026-08-11-design-surface.md has
// asserted that line numbers were stripped from EVERY citation in the
// file for three review rounds, and each round has found one more.
//
//	round 4  — mouse.go:233 still had one
//	round 5  — composer.go:398,403 still had one
//	this one — wysiwyg.gooey:69 still had one
//
// An absolute quantifier in prose is a claim about a SET, which is the
// one kind of claim a reader cannot check by reading the sentence. So the
// sentence is now checked.
//
// THE CORPUS IS DERIVED FROM THE CLAIM, not listed: any file asserting it
// is checked, so a second document adopting the banner comes under this
// guard on the commit that adopts it. A path here would be the same
// mistake one level up.
//
// THE BANNER ITSELF IS EXEMPT, and it has to be — a banner that records
// WHICH citations it stripped necessarily quotes them, and that is the
// epitaph form this whole file is built around. The exemption is the
// leading HTML comment block, which is where the banner lives; a numbered
// citation anywhere else in the file is a live one.
func TestAStrippedCitationBannerIsTrue(t *testing.T) {
	const claim = "LINE NUMBERS WERE STRIPPED FROM EVERY CITATION IN THIS FILE"
	// A citation is a source path with a line number on it. Anchored on
	// the extension rather than on a backtick, because the form appears
	// both backticked and bare in this repo's prose.
	cite := regexp.MustCompile(`[A-Za-z0-9_./-]+\.(?:go|md|gooey|ya?ml):\d+`)

	var checked int
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); notOurs(n) ||
				(strings.HasPrefix(n, ".") && n != ".") {
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".md" {
			return nil
		}
		text, rerr := docText(path)
		if rerr != nil {
			return rerr
		}
		if !strings.Contains(text, claim) {
			return nil
		}
		checked++
		// Drop the leading HTML comment block — the banner — and check
		// what is left.
		rest := text
		if strings.HasPrefix(strings.TrimSpace(rest), "<!--") {
			if i := strings.Index(rest, "-->"); i >= 0 {
				rest = rest[i+len("-->"):]
			}
		}
		for _, m := range cite.FindAllString(rest, -1) {
			t.Errorf("%s says line numbers were stripped from EVERY citation in it "+
				"and still carries %q. Strip it — a dated decision record must not "+
				"be edited to track the tree, so the number will be wrong again "+
				"within the month, and the symbol name is what a reader searches "+
				"for. This banner has been wrong in three consecutive review "+
				"rounds; that is why this test exists rather than a fourth "+
				"correction.", path, m)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the tree: %v", err)
	}
	if checked == 0 {
		t.Fatal("no document claims its citations were stripped, so this guard is " +
			"checking nothing. Either the banner was reworded — re-anchor the " +
			"claim string — or the walk is not reaching docs/specs/")
	}
	t.Logf("checked %d document(s) claiming stripped citations", checked)
}

// joinWrapped is line i and line i+1 as one string, with the comment or
// list marker that opens the continuation stripped so the two halves meet
// as prose. `// LAST or it paints underneath.` has to become
// `LAST or it paints underneath.` or the join reads
// `must be declared // LAST` and a pattern with a `.{0,40}` gap survives
// only by luck.
//
// One line of lookahead, not a paragraph: the patterns are single
// phrases, and joining more would let a rule statement on line i be
// completed by an unrelated sentence three lines down. Raised in review
// of #458.
//
// WHITESPACE IS COLLAPSED, and leaving it uncollapsed made every literal
// space in this file a blind spot. continuationRe strips a `//`, `#`, `>`
// or `- ` marker — but a markdown LIST-ITEM BODY continuation has no
// marker, only indentation, so the join preserved it and produced
//
//	"…still returns the" + " " + "  deepest component…"
//
// with three spaces where every pattern here writes one. That is not one
// pattern's blind spot: it is retiredRule, retiredInputRule AND
// hitContractProblems at once, which makes it the widest instance yet of
// the class this file has recorded three times (the \blifted\b
// self-exemption, the whose/containing widening). Measured — the guard
// reported found=0 for docs/architecture/input.md, whose frozen-retarget bullet
// states the retired hit contract in exactly that shape.
// TestAWrappedRuleStatementIsStillCaught and
// TestAWrappedQualifierStillExempts both used UNINDENTED fixtures, so
// neither could see it. Raised in review of #478.
func joinWrapped(lines []string, i int) string {
	if i+1 >= len(lines) {
		return strings.Join(strings.Fields(lines[i]), " ")
	}
	return strings.Join(strings.Fields(
		lines[i]+" "+continuationRe.ReplaceAllString(lines[i+1], "")), " ")
}

// The markers a wrapped line can open with: a Go/`.gooey` comment, a
// markdown heading, list bullet, or blockquote.
//
// The heading form REQUIRES the space. `#+` alone also ate the `#430` in
// "#430 specifically disproved", which is a qualifier — so stripping the
// marker deleted the evidence that the sentence beside it was an epitaph,
// and docs/specs/2026-09-05-menu-item-icons.md was reported as teaching
// the rule it says was disproved. Found by running the guard, not by
// reading the regexp. Raised in review of #458.
var continuationRe = regexp.MustCompile(`^\s*(//+|#{1,6}\s|>+|[-*+]\s)\s*`)

// EMPHASIS IS INVISIBLE TO A READER AND FATAL TO A REGEXP. Every pattern
// in retiredRule and retiredInputRule is a phrase of five to nine words,
// matched literally; markdown puts `*` and `_` INSIDE those phrases and
// backticks around the identifiers in them. "hit-testing is *not*
// lifted" is the same sentence as "hit-testing is not lifted" to
// everybody except `\b(is|are|was|were) not lifted`, and that is not a
// hypothetical: docs/learn/howto/howto-popup.md:41 stated the retired
// INPUT rule, in a file the scan read, and the two asterisks were the
// whole reason it survived. Raised in review of #478.
//
// Applied to BOTH sides — the claim and its qualifier — because a
// correction written as "it **is** lifted" would otherwise be as
// invisible as the claim was, and the guard would report a corrected
// site. Stripping is deliberately crude: these patterns never contain
// `*`, `_` or a backtick, so removing every one of them cannot make a
// pattern stop matching text it used to match.
var emphasisRe = regexp.MustCompile("[*_`]+")

func unemphasize(s string) string { return emphasisRe.ReplaceAllString(s, "") }

func statesTheRetiredRule(line string) bool { return matchesAny(line, retiredRule) }

func statesTheRetiredInputRule(line string) bool { return matchesAny(line, retiredInputRule) }

// matchesAny is where unemphasize lives, rather than at the scan site,
// so the fire tests below ask the patterns about exactly the text the
// scan asks them about. Normalizing only in the scan would leave those
// tests pinning the patterns against raw lines — a harness and a
// subject reading different strings, which is how a guard passes its
// own fixtures and misses the tree.
func matchesAny(line string, res []*regexp.Regexp) bool {
	line = unemphasize(line)
	for _, re := range res {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

// retiredInputRule matches a line asserting that HIT-TESTING answers by
// document order — the claim #465 retired, and the one this file had no
// pattern for until #478.
//
// The asymmetry with retiredRule is deliberate and worth naming. The
// paint rule was an INSTRUCTION ("declare it last"), so its patterns
// hunt imperatives. The input rule was a CAVEAT — every corrected paint
// site added a sentence explaining that the freedom it had just granted
// applied to paint only — so its patterns hunt the shapes a caveat
// takes: what the walk does ("walks document order", "prefers later
// siblings"), what it is not ("not lifted"), what it does not know
// ("knows nothing about this marker"), and what the marker therefore
// buys ("moves paint, not input", "responsible for its own routing").
//
// That is why the four surviving sites were invisible: none of them
// instructs anybody to declare anything. Raised in review of #478.
var retiredInputRule = []*regexp.Regexp{
	// What the walk was said to do.
	regexp.MustCompile(`(?i)hit-?test(ing|s)?\b.{0,60}?\bwalks? (the )?(plain |ordinary )?(document|tree) order`),
	// THE NOUN FORM. Every pattern above conjugates the walk as a VERB
	// — "hit-testing walks document order" — and the claim reads the
	// same with the walk as the SUBJECT instead: "the HIT-TEST walk,
	// which runs in document order". apps/wysiwyg/statusaddr.go:539 said
	// exactly that, live in the tree, through the whole of #478's sweep,
	// and the guard reported nothing. A predicate assembled from the
	// phrasings you can see is a sample of the ways the thing can be
	// said — the fourth time this file has recorded that finding.
	// Raised in review of #458.
	//
	// `hit-?test` and NOT a bare `hit walk`: correctionResidueRule's
	// sample "The hit walk still uses document order" belongs to the
	// residue family, which is scanned with a STRICTER qualifier set,
	// and catching it here would move it into the laxer one.
	regexp.MustCompile(`(?i)hit-?test(ing)?[ -]walk\b.{0,40}?\b(runs?|proceeds?|goes|happens|is|are) in (plain |ordinary )?(document|tree) order`),
	regexp.MustCompile(`(?i)hit-?test(ing|s)?\b.{0,60}?\b(prefers|takes|favou?rs) (the )?(later|last) sibling`),
	regexp.MustCompile(`(?i)(later|last) sibling still (takes|wins|gets) (a|the) (press|click)`),
	regexp.MustCompile(`(?i)hit-?test(ing|s)?\b.{0,40}?\blast sibling first`),
	// What it was said not to be.
	regexp.MustCompile(`(?i)(hit-?test(ing)?|input|clicks?|presses?|the hit walk)\b.{0,40}?\b(is|are|was|were) not lifted`),
	regexp.MustCompile(`(?i)input (was|is) not lifted`),
	// What the RANK was said to buy, which is the same caveat one noun
	// over. This is the paragraph CLAUDE.md carried until #465 — the
	// most load-bearing statement of the retired input rule in the
	// repo, because that file's instructions override default behaviour
	// for every agent working here — and nothing in this list matched a
	// word of it. A guard that cannot detect the restoration of the
	// exact text its own change deleted is a guard written from the
	// diff's right-hand side. Raised in review of #478.
	regexp.MustCompile(`(?i)\branks? orders? paint and nothing else`),
	regexp.MustCompile(`(?i)hit-?test(ing)?\b.{0,40}?\b(ever )?becomes? rank-aware`),
	// What it was said not to know.
	regexp.MustCompile(`(?i)knows nothing about (this|the) marker`),
	regexp.MustCompile(`(?i)knows nothing about (the )?(overlay )?ranks?`),
	regexp.MustCompile(`(?i)hit-?test(ing)? ignores the overlay layer`),
	// What the marker was therefore said to buy — and not buy.
	//
	// There is no separate `moves paint,? not input` entry: the pattern
	// below matches everything it did and more, so keeping both meant one
	// that could never be the reason a line was caught. Deleting it was
	// SILENT under mutation — which is what a subsumed pattern always is,
	// and why the per-pattern loop in the fire test cannot see the
	// difference between subsumed and working. Found in review of #478,
	// the same finding retiredRule's `document order is z-?order` entry
	// produced in review of #458.
	regexp.MustCompile(`(?i)paint,? not (the )?(input|clicks?|presses?)\b`),
	regexp.MustCompile(`(?i)responsible for its own routing`),
	// IMPERATIVE FORMS, none of which is live today. Added now for the
	// reason retiredRule's imperatives were: a list drafted only from the
	// sentences you can see is a sample of the ways the thing can be
	// said, and this file has been caught by that three times.
	regexp.MustCompile(`(?i)declar(e|es|ed|ing)\b.{0,40}\blast\b.{0,40}\bto (be hit|take the (press|click))`),
	regexp.MustCompile(`(?i)to (be hit|get the (press|click)) first,? declare it last`),
}

// qualifiers are the phrases that make a statement of the old rule
// acceptable. Two families, and the distinction is the point:
//
//   - the CORRECTION — the sentence is stating the current rule, which
//     always involves the second layer, a rank, or the marker;
//   - the EPITAPH — the sentence is quoting the old rule in order to say
//     it is dead, which every good comment about this does.
//
// A THIRD FAMILY USED TO BE ADMITTED and is gone: naming the hit walk
// earned a line an exemption, on the ground that hit-testing genuinely
// answered by document order. #465 made FocusManager.HitTest ask
// overlayOf, so that premise died and the exemption went with it — see
// TestNamingTheHitWalkNoLongerExemptsALine, and retiredInputRule, which
// now catches the claim the exemption used to wave through.
//
// This paragraph described the deleted family as live for a whole review
// round after the slice stopped carrying it: the header outliving the
// function, in the file whose thesis is that a description outlives its
// subject. Corrected in review of #478 — where the correction itself
// then said the test was "thirty lines below" a name that is a
// thousand lines below, and called this a "plain slice literal" over
// two appends. A description of a neighbour is a line number wearing
// prose, and it goes stale the same way; the symbol name is what a
// reader searches for.
//
// Compiled ONCE, like retiredRule above. This was a function returning a
// fresh slice, recompiling nine regexps on every call; the recompile was
// fixed by hoisting, and the closure it was extracted from lingered for
// a release. It is the CONCATENATION of the two halves below rather than
// a literal of its own, which is the whole point of splitting them.
// Raised in review of #458.
//
// THE TWO HALVES ARE SPLIT because the input guard can share exactly
// one of them, and finding out which was the interesting part of #478.
//
// The EPITAPH half is plane-agnostic: "used to say", "no longer",
// "superseded" bury whichever rule the sentence beside them states, and
// a corrected site reads the same on either plane.
//
// The CORRECTION half is NOT, and sharing it whole would have made the
// input guard useless in the one place it was most needed. Two of these
// patterns exempt the very sentence they should catch:
//
//   - `\blifted\b` matches "hit-testing, WHICH IS NOT LIFTED" — the
//     retired input claim qualifies itself, on its own line, every time
//     it is written;
//   - `#4(37|38|39)` marks a PAINT correction, and this sweep's house
//     style is to state the paint rule and the input divergence in one
//     comment — so the citation two lines up waved through the caveat
//     beside it. docs/learn/07-app-chrome.md:91 was live, in the tree,
//     and invisible to the first draft of the input guard for both
//     reasons at once.
//
// So the input guard gets inputCorrectionRes: the things that can only
// be said by someone describing the CURRENT walk.
var qualifierRes = append(append([]*regexp.Regexp{}, paintCorrectionRes...), epitaphRes...)

var paintCorrectionRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)two layers|second (paint )?layer|overlay layer`),
	regexp.MustCompile(`(?i)gooey\.Overlay|OverlaysPage|OverlayRank|\bis a gooey\.Overlay\b`),
	regexp.MustCompile(`(?i)\blifted\b|\blifts\b`),
	// RANK, NARROWLY. This was a bare `\brank(s|ed)?\b`, and the bare word
	// appears in ordinary prose about ordering all over the repo — so it
	// was not evidence that a nearby sentence had been corrected, it was
	// a mask. It hid a live stale site in overlayrank_test.go: the word
	// "higher-ranked" one line above "the framework tells it to declare
	// the MenuBar last" was enough to qualify the retired rule as
	// current, inside the file that most explains the new one. The forms
	// below carry the meaning the bare word does not.
	// Raised in review of #458.
	regexp.MustCompile(`(?i)OverlayRank|overlay rank|rank(s|ed)? (it|them|the layer|above|over|beats|higher|lower)|by rank|rank order|equal ranks?`),
	// #465 alongside the paint issues, because a sentence correcting
	// either plane cites it by house style.
	//
	// THE INPUT GUARD DOES NOT SHARE THIS LIST — this comment said it
	// did, which is the reading that gets inputCorrectionRes's own #465
	// entry deleted as redundant, silently narrowing the guard to four
	// patterns. The correction halves are deliberately separate
	// (inputCorrectionRes + epitaphRes is what the input scan uses), and
	// TestThePaintCorrectionDoesNotExemptTheInputClaim measures the
	// separation. Only the EPITAPHS are shared. The sentence was written
	// before the split and outlived it by one commit. Raised in review of
	// #478.
	regexp.MustCompile(`#4(37|38|39|65)|#430`),
}

// scanFilesForResidue binds correctionResidueRule to the qualifier set it
// has to be scanned with, because THE PAIRING IS THE RULE.
//
// Scanning the residue family with inputQualifierRes — the epitaphs
// included — restores the exact self-exemption the family exists to
// close: the sentence "paint NO LONGER needs it and hit-testing still
// does" carries an epitaph of its own, attached to the other plane.
//
// It is a function rather than two argument lists because it was two
// argument lists first, and weakening ONE of them was SILENT under
// mutation: the repo scan and the fixture arm each spelled the pairing
// out, so either could be got wrong on its own while the other kept the
// suite green. A rule written twice is a rule that only half of the
// callers will receive the next fix. Raised in review of #478.
func scanFilesForResidue(t testing.TB, files []string) []string {
	t.Helper()
	return scanFilesForRetiredRule(t, files, residueRule)
}

var residueRule = rulePlane{
	states:    statesTheCorrectionResidue,
	prefilter: inputPrefilterWords,
	quals:     inputCorrectionRes,
	of:        supersededOfInput,
	plane:     planeInput,
	advice: "That is the residue of a correction that stopped halfway: paint " +
		"was described as lifted and the hit walk was left behind. " +
		"Since #465 both derive their order from overlayOf. An " +
		"epitaph does NOT excuse this one — say what the walk does " +
		"now (the markers are inputCorrectionRes), because \"no " +
		"longer\" in the same sentence is exactly what the live " +
		"instance of this said.",
}

// correctionResidueRule is the shape a HALF-FINISHED correction leaves
// behind, and it is a separate list because it needs a stricter qualifier
// than everything else here.
//
// Nobody writes "paint no longer needs it and hit-testing still does"
// from scratch. It is what an edit produces when the heading gets
// rewritten and the paragraph under it does not — and it was live in
// docs/learn/concepts/overlays.md eight lines below a heading #478 had
// already rewritten.
//
// THE EPITAPHS DO NOT QUALIFY IT, which is the whole reason for the
// second list. The residue sentence CONTAINS an epitaph — "paint NO
// LONGER needs it" — attached to the other plane, so scanning it with
// inputQualifierRes exempts it on its own words. That is the same
// self-exemption as `\blifted\b` matching "hit-testing is NOT lifted",
// found for the third time in this file and measured here: the fixture
// arm in TestTheDocGuardsFireOnAFixtureTree was SILENT until this list
// existed.
//
// So a residue sentence is excused only by inputCorrectionRes — a
// statement of what the walk does NOW. That is the right bar: the
// failure mode being caught is a correction that stopped halfway, and
// the evidence that it did not is the corrected sentence, not the word
// "no longer" sitting somewhere in the same paragraph.
var correctionResidueRule = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(hit-?test(ing)?|the hit walk|input)\b.{0,20}?\bstill (does|is|walks|needs|uses)\b`),
	regexp.MustCompile(`(?i)still (walks|uses) (plain |ordinary )?document order`),
}

func statesTheCorrectionResidue(line string) bool {
	for _, re := range correctionResidueRule {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

// inputCorrectionRes is the correction half for the INPUT plane, and
// every entry names something only the post-#465 walk does. None of them
// can be written by a sentence stating the retired rule, which is the
// property paintCorrectionRes turned out not to have.
var inputCorrectionRes = []*regexp.Regexp{
	regexp.MustCompile(`#465`),
	regexp.MustCompile(`(?i)overlayOf|asks the same (rule|question|two questions|membership)`),
	regexp.MustCompile(`(?i)hit-?test(ing)?\b.{0,40}?\b(asks|is lifted|is layer-aware|is rank-aware)`),
	regexp.MustCompile(`(?i)(input|the click|the press) (agrees|asks the same|is lifted too)`),
	regexp.MustCompile(`(?i)membership-and-rank`),
}

// historyEpitaphRes is the plane-NEUTRAL half: a sentence marked as
// history, in words that say nothing about which rule is being retired.
// Every plane can use it.
var historyEpitaphRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)used to (say|state|be)|is what this said|is what this used to`),
	regexp.MustCompile(`(?i)superseded|no longer|stopped being|was never|not any more|retired`),
}

// epitaphRes is historyEpitaphRes PLUS the Z-ORDER PLANE'S OWN
// corrections, and it belongs to that plane alone.
//
// The two added patterns are what people write when they retire
// "declare it last": an overlay host's position is `incidental` now,
// the marker `decides nothing`, the layer's `position is free`. On
// zOrderRule they are epitaphs in the strict sense. On the other two
// planes they say nothing at all — whether declaration order is
// incidental has no bearing on whether Hidden renders content or on
// whether the hit walk is lifted.
//
// SHARED WHOLE THEY WERE MASKS. qualifiedIn clears a hit when ANY entry
// matches a ±2-line window, so a sentence about declaration order two
// lines away exempted a false sentence on a different plane. Reproduced
// in review of #458 round 16 with a four-paragraph fixture in which the
// input and visibility guards both stayed green on exactly the two
// sentences they exist to catch; removing these two patterns made both
// fire. TestAnOverlayPositionEpitaphDoesNotExemptTheOtherPlanes is that
// fixture, kept.
//
// THE ARGUMENT WAS ALREADY IN THIS FILE, one plane over: costEpitaphRes
// was narrowed further still in an earlier round, and its doc states
// the general rule. It was measured for costRule and not carried to its
// siblings — which is the failure this whole branch is about, and the
// one components/overlayclaims_test.go records in its own words.
//
// WHY THE SPLIT IS HERE AND NOT AT costEpitaphRes' NARROWER LINE: the
// `no longer` family is a live marker on the input plane, not a mask.
// docs/specs/2026-09-05-overlay-ranks.md:145 marks its retired hit-walk
// paragraph with exactly "no longer true", and narrowing input to the
// cost plane's pair reddened it — measured, not argued.
var epitaphRes = append(append([]*regexp.Regexp{}, historyEpitaphRes...),
	regexp.MustCompile(`(?i)by convention|convention,? not|incidental|heuristic|arbitrary`),
	regexp.MustCompile(`(?i)do not go looking|does not decide|decides nothing|position is free`),
)

var inputQualifierRes = append(append([]*regexp.Regexp{}, inputCorrectionRes...), historyEpitaphRes...)

// THE HIT-TEST EXEMPTION IS GONE, and its removal is part of #465
// rather than a tidy-up.
//
// It read `(?i)hit-?test|hit order|HitTest` and was applied to the
// matching line alone. The justification was explicit and, at the time,
// true: "hit-testing genuinely still walks document order, so a line
// about the hit walk may say 'last' and mean it — but it has to name the
// walk to earn that." #465 made FocusManager.HitTest ask overlayOf, the
// same membership-and-rank rule paint derives its order from, so
// position no longer decides anything the hit walk answers on its own.
//
// An exemption outliving its premise is worse than no exemption, because
// it is a hole shaped like the exact sentence that is now wrong: any
// line saying "later siblings win the click" would have named the walk
// and been waved through, in the one file the reader most needs to be
// right. This guard exists because a description outlives its subject;
// it does not get to keep one of its own.

// TestASupersessionBannerIsScopedToItsOwnPlane pins the exemption's two
// bounds, because a whole-file exemption is the widest thing in this
// guard and both of its edges were wrong.
//
// The fixtures are synthetic on purpose. Pointed at the real spec this
// would pass the day somebody rewrote that file for an unrelated reason,
// and the mechanism is what has to hold — docs/specs/2026-08-30-overlay-
// layer.md is the sample that found it, not the property.
//
// Raised in review of #478.
func TestASupersessionBannerIsScopedToItsOwnPlane(t *testing.T) {
	// A ranks banner: paint's epitaph, and a passing mention of
	// hit-testing that is a CROSS-REFERENCE and not a supersession —
	// exactly the head of the spec that found this.
	ranks := []string{
		"# Overlays paint in a layer",
		"",
		"**Superseded in part by:** the overlay ranks spec (#439) —",
		"ordering *within* the layer is now RANKED, not document order.",
		"`component.go`'s `Overlay` doc points readers here for the",
		"hit-testing gap, which is why the pointer runs both ways.",
	}
	if !declaresItselfSuperseded(ranks, supersededOf) {
		t.Error("a banner declaring the OVERLAY ordering superseded does not exempt " +
			"the file from the z-order scan. Dated specs depend on this: measured, " +
			"deleting the exemption lights up six of them at once")
	}
	if declaresItselfSuperseded(ranks, supersededOfInput) {
		t.Error("a banner about the RANKS exempts the file from the INPUT scan. " +
			"That is how the most detailed statement of the rule #465 retired — " +
			"\"the marker moves paint, not input\" — sat thirty lines under a " +
			"banner that said nothing about input and was never scanned")
	}

	// AND THE PLANE'S OWN BANNER STILL WORKS, or the scoping above is
	// just a guard that can never be satisfied.
	input := []string{
		"# Overlays paint in a layer",
		"",
		"**The hit-testing gap below is superseded by #465** — the walk",
		"asks overlayOf now.",
	}
	if !declaresItselfSuperseded(input, supersededOfInput) {
		t.Error("a banner declaring the HIT-TESTING gap superseded does not exempt " +
			"the file from the input scan, so a dated record has no way to keep " +
			"its own history")
	}

	// TWO KEYWORDS ARE NOT A CLAIM. Scoping the plane alone did not close
	// the hole: "superseded" in one line and "hit-testing" in another
	// satisfied a whole-head match, which is precisely the ranks banner
	// above. The two have to be one statement, joined at most across a
	// wrap.
	scattered := []string{
		"# A spec",
		"",
		"This section is superseded.",
		"",
		"Elsewhere in the head, a sentence about hit-testing that",
		"supersedes nothing at all.",
	}
	if declaresItselfSuperseded(scattered, supersededOfInput) {
		t.Error("two keywords in different sentences bought a whole-file exemption. " +
			"A banner earns silence by SAYING the rule is superseded, not by " +
			"containing both words somewhere in twenty lines")
	}

	// AND A WRAPPED BANNER IS STILL ONE STATEMENT, or the tightening
	// above turns into a rule about where a line break falls.
	wrapped := []string{
		"# A spec",
		"",
		"The hit-testing gap this records is superseded by",
		"#465, which taught the walk the two layers.",
	}
	if !declaresItselfSuperseded(wrapped, supersededOfInput) {
		t.Error("a banner wrapped at 72 columns is not read as one statement, so " +
			"whether a file is exempt depends on where its line breaks fall")
	}
}

// TestTheDocGuardsFireOnAFixtureTree is the honesty arm for the two
// scans, and it exists because everything else here is exercised only
// against THE REPO'S CURRENT CONTENTS.
//
// That is the whole failure mode. A guard is a negative assertion: it
// reports PASS when the tree is clean and when the guard has stopped
// working, and the only way to tell those apart is to hand it something
// dirty. Handing it the repo cannot do that, because the repo is the
// thing being kept clean — so five separate mutations of these guards
// came back SILENT in review of #478, not because the guards were right
// but because the sentences they had stopped catching were the ones this
// PR had just deleted.
//
// The fixtures are synthetic, in a temp dir, walked by the same
// docFilesIn the real scan uses. Each is a phrasing the guard exists to
// catch, paired with the same phrasing carrying its qualifier — because
// "reject everything" satisfies every dirty arm on its own.
func TestTheDocGuardsFireOnAFixtureTree(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		caught bool
	}{
		{
			// #478's finding 1: one plane's epitaph bought silence on the
			// other plane's live claim, and it was thirty lines away.
			name: "a paint-plane banner does not exempt an input claim",
			body: "# A dated record\n\n" +
				"**Superseded in part by:** the overlay ranks spec (#439) — ordering\n" +
				"*within* the layer is now RANKED, not document order.\n\n" +
				"## Some section, thirty lines down\n\n" +
				"filler\nfiller\nfiller\nfiller\nfiller\nfiller\nfiller\nfiller\n" +
				"filler\nfiller\nfiller\nfiller\nfiller\nfiller\nfiller\nfiller\n" +
				"But `Overlay` is a public interface, and the walk knows nothing\n" +
				"about it. **The marker moves paint, not input.**\n",
			caught: true,
		},
		{
			name: "an input-plane banner does exempt it",
			body: "# A dated record\n\n" +
				"**The hit-testing gap below is superseded by #465** — the walk asks\n" +
				"overlayOf now, and the paragraph is kept as history.\n\n" +
				"But `Overlay` is a public interface, and the walk knows nothing\n" +
				"about it. **The marker moves paint, not input.**\n",
			caught: false,
		},
		{
			// The residue of a half-finished correction, which no pattern
			// drafted from a shipped sentence reaches.
			name: "the residue of a correction is caught",
			body: "# A guide\n\nBeing last used to be the only thing keeping an overlay\n" +
				"on top. Now paint no longer needs it and hit-testing still does.\n",
			caught: true,
		},
		{
			name: "the same sentence marked as history is not",
			body: "# A guide\n\nThe paragraph used to say paint no longer needs it and\n" +
				"hit-testing still does. Since #465 the hit walk asks overlayOf.\n",
			caught: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fixture.md"),
				[]byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			files := docFilesIn(t, dir)
			if len(files) != 1 {
				t.Fatalf("the fixture walk found %d files, want 1 — this arm is "+
					"about what the scan REPORTS, so it has to be reading the "+
					"fixture", len(files))
			}
			found := scanFilesForRetiredRule(t, files, inputRule)
			found = append(found, scanFilesForResidue(t, files)...)
			if got := len(found) > 0; got != tc.caught {
				t.Errorf("the input scan reported=%v, want %v, for:\n%s\n%s", got,
					tc.caught, tc.body, strings.Join(found, "\n"))
			}
		})
	}
}

// TestAnOverlayPositionEpitaphDoesNotExemptTheOtherPlanes is the
// counterfactual for the epitaph split, and it is a fixture through the
// real scan rather than a qualifiedIn call, because the defect was in
// the WINDOW: the masking sentence and the false one are on different
// lines, which a per-line check cannot express.
//
// The two bodies below are the reproduction from review of #458 round
// 16 and its repair. Before the split both `caught` rows were green —
// an overlay-position epitaph two lines away exempted a retired
// hit-walk sentence and a retired Hidden sentence, on planes where
// "the position is incidental" is not a statement about anything.
//
// THE want:false ROWS ARE WHAT STOP THE NARROWING GOING TOO FAR, and
// they are not symmetry for its own sake: narrowing these two planes to
// the cost plane's pair — which is what the round suggested — reddened
// docs/specs/2026-09-05-overlay-ranks.md, whose retired hit-walk
// paragraph is marked with exactly "no longer true". A guard that makes
// a correct epitaph unwritable sends its reader to delete the history
// instead of the claim.
func TestAnOverlayPositionEpitaphDoesNotExemptTheOtherPlanes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		plane  rulePlane
		caught bool
	}{
		{
			name: "an overlay-position epitaph does not exempt a retired hit-walk sentence",
			body: guardPad +
				"An overlay host's declaration order is incidental now.\n\n" +
				"Hit-testing takes later siblings before earlier ones, so the last\n" +
				"sibling declared wins the press.\n",
			plane:  inputRule,
			caught: true,
		},
		{
			name:   "and a plane-neutral marker still does",
			body:   guardPad + "Hit-testing takes later siblings before earlier\nones is what this used to say.\n",
			plane:  inputRule,
			caught: false,
		},
		{
			name: "an overlay-position epitaph does not exempt a retired Hidden sentence",
			body: guardPad +
				"Hidden occupies space and paints nothing.\n\n" +
				"The position of the layer is incidental.\n",
			plane:  visibilityRule,
			caught: true,
		},
		{
			name:   "and a plane-neutral marker still does",
			body:   guardPad + "Hidden occupies space and paints nothing, which is no longer true.\n",
			plane:  visibilityRule,
			caught: false,
		},
	} {
		t.Run(tc.plane.plane+": "+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fixture.md"),
				[]byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			files := docFilesIn(t, dir)
			if len(files) != 1 {
				t.Fatalf("the fixture walk found %d files, want 1 — this arm is "+
					"about what the scan REPORTS, so it has to be reading the "+
					"fixture", len(files))
			}
			found := scanFilesForRetiredRule(t, files, tc.plane)
			if got := len(found) > 0; got != tc.caught {
				t.Errorf("the %s scan reported=%v, want %v, for:\n%s\n%s",
					tc.plane.plane, got, tc.caught, tc.body, strings.Join(found, "\n"))
			}
		})
	}
}

// guardPad is 25 lines of nothing, enough to push what follows it past
// declaresItselfSuperseded's 20-line head window. Its content is inert:
// no phrase in it is a claim, a qualifier or a prefilter word.
const guardPad = "A fixture document.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n" +
	"Nothing here states a rule.\n\n"

// TestTheContractGuardFiresOnAFixtureTree is the same arm for the
// ancestor-clause guard, and it is here for the same reason: keyed on
// "among those WHOSE", that guard could not see CLAUDE.md's "among those
// CONTAINING" and reported nothing for two review rounds. Widening the
// pattern against the repo alone proves nothing once the repo has been
// corrected to the phrasing the pattern already matched.
func TestTheContractGuardFiresOnAFixtureTree(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		caught bool
	}{
		{"the CLAUDE.md phrasing, unqualified",
			"HitTest returns the component that paints last among those containing\n" +
				"the cell, comparing candidates on what appendByRank orders by.\n", true},
		{"the mouse.go phrasing, unqualified",
			"the one that paints last among those whose arranged bounds contain\n" +
				"the cell.\n", true},
		{"either phrasing with the clause",
			"the one that paints last among those whose arranged bounds — and every\n" +
				"ancestor's bounds — contain the cell.\n", false},
		// THE QUALIFIER ABOVE THE CLAIM. Both arms above put it after,
		// so the window's missing upward reach was unpinned — see
		// spanWindow. This is the shape a dated record takes when its
		// epitaph is repositioned to lead the paragraph rather than
		// trail it, which is a live phrasing in docs/specs/.
		//
		// PADDED PAST THE HEAD, and the first spelling of these two arms
		// was not. An epitaph on line 1 is a HEAD BANNER, which exempts
		// the whole file through declaresItselfSuperseded — so both arms
		// passed for a reason that had nothing to do with the window,
		// and the must-fire one failed outright. Measured, not reasoned
		// about. The pad puts the epitaph below the 20-line head so the
		// only thing that can qualify the claim is proximity.
		{"the epitaph leads the paragraph",
			guardPad +
				"Superseded by #465, which made the walk answer by overlay layer.\n" +
				"\n" +
				"the one that paints last among those whose arranged bounds\n" +
				"contain the cell.\n", false},
		// ...and the paired must-fire arm, because a negative assertion
		// passes for any reason: push the same epitaph out of reach and
		// the identical claim has to be reported again. Without this the
		// arm above would go green on a guard that reported nothing at
		// all.
		{"the epitaph too far above to count",
			guardPad +
				"Superseded by #465, which made the walk answer by overlay layer.\n" +
				"\n\n\n\n" +
				"the one that paints last among those whose arranged bounds\n" +
				"contain the cell.\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fixture.md"),
				[]byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			found, _ := hitContractProblems(t, docFilesIn(t, dir))
			if got := len(found) > 0; got != tc.caught {
				t.Errorf("the contract guard reported=%v, want %v, for:\n%s\n%s", got,
					tc.caught, tc.body, strings.Join(found, "\n"))
			}
		})
	}
}

// TestAWrappedPrefilterWordStillReachesTheLoop is finding 3 of the
// review of #458, and it is a whole-FILE failure rather than a
// whole-statement one.
//
// prefilterWords carries one multi-word entry, "end of". The line loop
// joins wrapped lines; the prefilter that decides whether that loop runs
// at all did not, so a wrap falling between "end" and "of" made the
// substring absent and the entire file was skipped. Two retiredRule
// patterns need that word, and in a wrapped file only their "bottom"
// spelling could ever fire.
//
// NEITHER EXISTING ARM COULD SEE IT. The per-pattern fire tests hand the
// patterns single lines and never run the prefilter;
// TestAWrappedRuleStatementIsStillCaught exercises the line loop, which
// is downstream of the gate. So this one goes through the FILE scan, and
// the unwrapped arm beside it is what says the fixture is caught for the
// prefilter's sake rather than the pattern's.
func TestAWrappedPrefilterWordStillReachesTheLoop(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"wrapped between its two words",
			guardPad +
				"A MenuBar belongs at the end\n" +
				"of its container so the dropdown paints on top.\n"},
		// The control. If this one failed too, the fixture would be
		// telling us about the pattern and not about the gate.
		{"on one line",
			guardPad +
				"A MenuBar belongs at the end of its container so the dropdown paints on top.\n"},
		// EMPHASISED, which is the same hole one layer over and the one
		// the hit-contract prefilter fixed for itself in this PR while
		// this one did not. `**end** of` contains neither "end of" nor
		// anything folding recovers, so the file was skipped WHOLE — a
		// silent skip, not a loud one, and the vacuity floor cannot see
		// a file that never entered the walk. Raised in review of #458.
		{"emphasised across the entry",
			guardPad +
				"A MenuBar belongs at the **end** of its container so the dropdown paints on top.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The ONLY prefilter word in the body is the wrapped one —
			// otherwise the gate opens for an unrelated reason and the
			// arm measures nothing.
			for _, w := range prefilterWords {
				if w == "end of" {
					continue
				}
				if strings.Contains(prefilterText(tc.body), w) {
					t.Fatalf("the fixture carries the prefilter word %q, so the gate "+
						"opens whatever happens to %q and this arm proves nothing", w, "end of")
				}
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fixture.md"),
				[]byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			found := scanFilesForRetiredRule(t, docFilesIn(t, dir), zOrderRule)
			if len(found) == 0 {
				t.Errorf("the paint scan reported nothing for:\n%s", tc.body)
			}
		})
	}
}

// TestAnEmphasizedPrefilterPhraseStillReachesTheLoop is finding 4, the
// same gate one plane over and one normalization short.
//
// hitContractWant unemphasizes before matching, for a measured reason:
// `paints? last among` cannot match `paints last** among`, so the two
// files that teach this rule to a human reader were the two the guard
// never judged. The prefilter still read the raw body and looked for the
// two-word "among those " — so `among **those** whose` skipped the file
// entirely, and `found` stayed at whatever the other files contributed,
// which means the vacuity floor did not notice either.
func TestAnEmphasizedPrefilterPhraseStillReachesTheLoop(t *testing.T) {
	body := guardPad +
		"the one that paints last among **those** whose arranged bounds\n" +
		"contain the cell.\n"
	if strings.Contains(strings.ToLower(body), "deepest") {
		t.Fatal("the fixture carries the other prefilter word, so the gate opens " +
			"whatever happens to the emphasized one and this test proves nothing")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fixture.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	found, _ := hitContractProblems(t, docFilesIn(t, dir))
	if len(found) == 0 {
		t.Errorf("the contract guard reported nothing for a claim whose only "+
			"prefilter phrase carries emphasis inside it:\n%s", body)
	}
}

// declaresItselfSuperseded exempts a whole file whose HEAD says the rule
// below it is dead. That is for the dated decision records: a spec is a
// record of what was decided on its date and rewriting its body would
// falsify the history it exists to keep, so the honest repair is a banner
// at the top — which the per-line window cannot see from thirty lines
// down. Deleting the exemption is not an option: measured, it lights up
// six dated specs at once, which is the history it exists to protect.
//
// Scoped to the head deliberately. A "superseded" note buried in the
// middle of a long document does not reach a reader who lands on a
// section, so it does not buy the exemption either.
//
// AND SCOPED TO A PLANE, which it was not. `of` is the caller's plane,
// so a banner has to say it supersedes THAT rule rather than any rule
// about overlays. docs/specs/2026-08-30-overlay-layer.md is what found
// this: its banner declares the ordering *within* the layer superseded
// by #439 — a paint change — and that exempted the whole file from the
// INPUT scan, thirty lines above the most detailed statement of the rule
// #465 retired ("The marker moves paint, not input"). One plane's
// epitaph bought silence on the other's live claim.
//
// That is the same shape as the hit-test exemption this file deleted in
// #465: a hole shaped exactly like the sentence that has just become
// wrong. Raised in review of #478.
//
// AND IN ONE STATEMENT, not two matches anywhere in the head. Scoping
// the plane alone did not close it, measured: that same banner MENTIONS
// hit-testing — to say the cross-reference runs both ways — so
// "superseded" on line 6 and "hit-testing" on line 10 satisfied a
// whole-head match and the file stayed exempt. Two keywords in one
// banner are not a claim; a sentence saying THIS rule is superseded is.
// The join is the same one-line lookahead the per-line scan uses, so a
// banner wrapped at 72 columns still reads as one statement.
func declaresItselfSuperseded(lines []string, of *regexp.Regexp) bool {
	head := 20
	if len(lines) < head {
		head = len(lines)
	}
	for i := range lines[:head] {
		for _, s := range []string{lines[i], joinWrapped(lines, i)} {
			if supersededRe.MatchString(s) && of.MatchString(s) {
				return true
			}
		}
	}
	return false
}

// BOTH HALVES REQUIRED. Keying on the bare word "superseded" exempted a
// file's ENTIRE body on the strength of a banner that might be about
// anything — an allow-list by accident, which is the thing this file's
// own comments argue against. Only the three intended specs match today,
// so this was latent rather than live, but the floor mattered: the
// exemption has to be about THIS rule. All three banners name the
// overlay layer already, so requiring it costs nothing. Raised in review
// of #458.
var (
	supersededRe = regexp.MustCompile(`(?i)superseded`)
	// The PAINT plane's supersession terms. A banner naming these
	// exempts a file from the z-order scan and from that one only.
	supersededOf = regexp.MustCompile(`(?i)overlay|z-?order`)
	// And the INPUT plane's. Deliberately NOT "overlay": that word
	// appears in the banner of every spec in this story, which is how a
	// ranks note came to exempt a live input claim. A banner earns
	// silence on the input rule by naming the input rule.
	supersededOfInput = regexp.MustCompile(`(?i)hit-?test|hit walk|input|#465`)
)

// qualifiedNear looks in a NARROW window around the hit — two lines each
// way, enough for one wrapped sentence and no more.
//
// THE FLOOR IS ONE LINE, AND THAT IS THE RESIDUAL HOLE — the residual
// one. The larger hole beside it, a rule statement WRAPPED across two
// comment lines matching neither, went unrecorded here until review of
// #458 and is now closed by joinWrapped rather than written down. What
// follows is the part that is still open.
//
// The window
// includes line i itself, so a single line carrying both the retired rule
// and a qualifier passes:
//
//	// A gooey.Overlay must be declared LAST.
//
// — the retired instruction and the marker name, in one sentence, which
// is the two-contradictory-rules-in-one-place shape the narrowing from
// six lines to two was done to kill, merely compressed further.
//
// It cannot be closed by excluding line i: several CORRECTED sites
// legitimately qualify themselves on their own line, docs/markup-reference.md
// among them, where the epitaph and the #430 citation sit in one sentence.
// Excluding i would make the guard reject the very phrasing the sweep
// produced.
//
// So the floor is recorded rather than fixed, next to the six-line
// finding, so the next person narrowing this knows where it is. Raised in
// review of #458.
//
// The window was six lines first, and mutation testing killed that
// version: a stale sentence re-introduced into components/menu.go and
// into cmd/browser/browser.gooey both passed, because each landed within
// six lines of prose correctly explaining the new rule. That is not a
// hypothetical — it is the EXACT shape of the bug this guard is for.
// #443 names components/popup.go as the costliest site precisely because
// it said "LAST, because document order is z-order" eight lines above a
// type that implements OverlaysPage; the file documented two
// contradictory rules and looked well-maintained doing it.
//
// So a file that explains the current rule must not thereby become a
// safe harbor for the old one. Two lines is the width of the epitaph
// every corrected site in this repo actually carries — "…is what this
// used to say" lands on the same line or the next one — and it is too
// narrow to reach a neighbouring paragraph that happens to be right.
func qualifiedNear(lines []string, i int) bool {
	return qualifiedNearSpan(lines, i, i)
}

// qualifiedNearSpan WAS qualifiedNear with the hit-test exemption read
// against the matched span rather than line i, and #465 deleted that
// exemption — so the `hit string` parameter went with it.
//
// #478 PROPOSED DELETING THE WRAPPER TOO, and the reading behind that is
// worth keeping even though the conclusion changed under it. The old doc
// defended the pair with "the CALL SITES mean different things — the
// scan passes the span it matched on, the guard's own fixtures pass a
// line", and the scan passes NEITHER: it calls qualifiedIn directly, and
// always has. A distinction defended between two callers that did not
// exist, in the file whose whole thesis is that a description outlives
// its subject. That half of the doc is what has gone.
//
// The span form stayed because #458's round gave it a real caller —
// TestAWrappedHitKeepsTheLineAboveItsWindow, the arm that pins the
// window EXTENDING rather than sliding. That is also what it is FOR: a
// statement can occupy two lines, and the ±2 window belongs either side
// of the WHOLE of it. Passing one index and computing the window around
// it slides the window down for a wrapped hit instead of widening it,
// silently dropping the line above — where a correction sits at least as
// often as below.
func qualifiedNearSpan(lines []string, first, last int) bool {
	return qualifiedIn(lines, first, last, qualifierRes)
}

// qualifiedIn is the same window against a GIVEN pattern list, which is
// what the input plane needs: the two guards share the epitaphs and not
// the corrections, so a caller has to be able to say which list.
func qualifiedIn(lines []string, first, last int, res []*regexp.Regexp) bool {
	block := spanWindow(lines, first, last, 2, 2)
	for _, re := range res {
		if re.MatchString(block) {
			return true
		}
	}
	return false
}

// spanWindow is the neighbourhood of a matched span, normalised: `before`
// lines above its FIRST line and `after` below its LAST, comment and list
// markers stripped, emphasis removed, joined as one string.
//
// JOINED AS PROSE, not with newlines. The qualifiers are phrases — "no
// longer", "used to say", "does not decide" — and a 72-column comment
// splits them exactly as readily as it splits the rule statements the
// scan joins for the same reason. It split one in the tree:
// components/menu_test.go wrapped "Last is no / longer what puts the
// dropdown above the content", so the correction the sweep wrote was
// invisible to the guard checking for it. Raised in review of #458.
//
// EXTRACTED SO THE TWO GUARDS CANNOT DRIFT APART, which they had.
// hitContractProblems computed its own window inline as `i, at+3` — zero
// lines ABOVE the claim — while qualifiedNearSpan's doc, twenty lines up
// in this same file, argues the window "belongs either side of the WHOLE
// of it ... silently dropping the line above, where a correction sits at
// least as often as below". The newest guard in the file had the shape
// the older one spent a round removing, and the cost is a FALSE POSITIVE:
// a correctly-marked statement whose epitaph leads its paragraph gets
// reported. That is a live phrasing here — repositioning an epitaph to
// LEAD a paragraph is what #458's own round did to a spec. Raised in
// review of #478.
//
// `before` and `after` are separate rather than one symmetric constant
// because the input-plane caller genuinely needs a longer reach below:
// its second obligation reads the ENUMERATION half of the sentence ("...
// are not hit"), which trails the claim by up to three wrapped lines in
// docs/architecture/input.md. Narrowing it to two to make the call look tidy
// would drop the enumeration out of the window and take that whole
// obligation with it. Asymmetry that is argued for is not the defect;
// asymmetry nobody chose is.
func spanWindow(lines []string, first, last, before, after int) string {
	lo, hi := first-before, last+after
	if lo < 0 {
		lo = 0
	}
	if hi >= len(lines) {
		hi = len(lines) - 1
	}
	parts := make([]string, 0, hi-lo+1)
	for _, l := range lines[lo : hi+1] {
		parts = append(parts, continuationRe.ReplaceAllString(l, ""))
	}
	// COLLAPSED WITH strings.Fields, the same normalisation joinWrapped
	// does and for the same reason, which this helper did not have. A
	// markdown list-item body continuation carries no marker, only
	// indentation, so continuationRe strips nothing from it and the join
	// produces "no   longer" where the unwrapped spelling reads "no
	// longer". Measured: the identical sentence answered qualifiedNear
	// false wrapped inside an indented list item and true flat — a guard
	// firing on prose that has already been corrected, which is the noise
	// this file argues gets a guard deleted. hitContractProblems takes
	// its window from here too, so a required clause split across an
	// indented wrap read as missing. Third instance of one class in this
	// file, which is why it is fixed in the shared helper. Raised in
	// review of #458.
	return unemphasize(strings.Join(strings.Fields(strings.Join(parts, " ")), " "))
}

// docFiles is every file in the tree that can teach somebody the rule:
// Go source (doc comments and fixture comments — the sites nothing else
// looks for, which is the scope question #443 asked and Elan answered),
// markdown, and .gooey markup, which says it ON SCREEN in the flagship
// demo.
//
// Dot-directories are pruned at EVERY depth, not just the top: this repo
// routinely has agent worktrees under .claude/worktrees/ holding whole
// checkouts of itself, and a top-anchored filter walks into them. vendor/
// is somebody else's prose entirely.
func docFiles(t *testing.T) []string { return docFilesIn(t, ".") }

// errGitUnavailable is what walkDocFiles returns when it cannot ask git
// which files are in the repo. It is a sentinel rather than a bare error
// because docFilesIn answers it with a SKIP and answers every other walk
// failure with a fatal: a tree where git cannot run is not this guard's
// business, and a tree it cannot walk is.
var errGitUnavailable = errors.New("git ls-files is unavailable, so these " +
	"guards cannot tell a repository file from a scratch one and would " +
	"report paths that are not in the repo")

// walkDocFiles is docFilesIn without a *testing.T, so the shared corpus
// below can build itself off any goroutine. The floor and the failure
// reporting stay with the caller, which is the half that needs the T.
func walkDocFiles(root string) ([]string, error) {
	// TRACKED FILES ONLY, FOR THE REPO WALK. The prune covers the two
	// untracked offenders CLAUDE.md names, and nothing else: a stray
	// notes.md, a CLAUDE-old.md kept beside a conflict resolution, any
	// scratch file in the root — each of them made these guards fail
	// naming a file that is not part of the repository, in a suite whose
	// subject IS the repository. Measured by a reviewer who hit it by
	// accident with one scratch file.
	//
	// git, not .gitignore parsing: the question is exactly "is this file
	// part of the repo", and git is the authority on it.
	//
	// A FAILURE TO LIST IS RETURNED, not swallowed, and the caller turns
	// it into a visible skip. This fell back to walking everything, with
	// "the floor below would then say so" as the argument, and the
	// sibling walk in components/ inherited the same sentence — until
	// review of #458 round 13 measured it. The floor catches a walk that
	// found too FEW files, while the failure mode being guarded —
	// untracked scratch files reaching the corpus — makes the walk
	// BIGGER and sails past it. So on a machine where git cannot run,
	// these guards were back to failing while naming paths that are not
	// in the repository, and the floor said nothing.
	tracked := map[string]bool{}
	if root == "." {
		listed, err := exec.Command("git", "ls-files", "-z").Output()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errGitUnavailable, err)
		}
		for _, p := range strings.Split(string(listed), "\x00") {
			if p != "" {
				tracked[filepath.ToSlash(p)] = true
			}
		}
	}

	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == root {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || notOurs(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		switch filepath.Ext(p) {
		case ".go", ".md", ".gooey":
			// THIS FILE quotes the rule in order to test for it, and it
			// is the only exemption in here. The path is the whole
			// path, not the basename: `filepath.Base` exempts a
			// same-named file at ANY depth, so a future
			// `packs/whatever/zorderdocs_test.go` would be skipped
			// silently — an exemption that grows by itself is the one
			// shape an exemption must not have. Raised in review of
			// #458.
			if filepath.ToSlash(p) == "zorderdocs_test.go" {
				return nil
			}
			if len(tracked) > 0 && !tracked[filepath.ToSlash(p)] {
				return nil
			}
			out = append(out, filepath.ToSlash(p))
		}
		return nil
	})
	return out, err
}

// docCorpus is the repo's doc tree read ONCE per process: path -> body.
//
// Five guards scan the whole tree — the two retired-rule sweeps, the hit
// contract, the stable-sort rule and citingPages — and each was
// re-running `git ls-files`, re-walking, and re-reading every tracked
// .go/.md/.gooey file. The scan loops still dominate (the comment on
// retiredRuleProblems is the record of that, and of the two attempts
// that did NOT help), so this is not sold as a rewrite of the cost. It
// removes the one part that is unambiguously repeated work, and the
// before/after is measured with the command that comment names rather
// than assumed.
//
// A FAILURE TO BUILD IS NOT A FAILURE. docText falls back to the disk,
// so a tree where the walk cannot run behaves exactly as it did before
// this cache existed — and the floor in docFilesIn is still what says
// the walk found nothing.
//
// ONLY THE REPO ROOT IS CACHED. The honesty arms point these same
// scanners at fixture directories written during the run, and a
// path->body map cannot tell a fixture rewritten in place from one it
// has already read. Fixture paths are simply absent from the map and go
// to disk — every honesty arm in this file writes under t.TempDir(), so
// none of them is served from here. The residual limit, stated rather
// than discovered: a test that rewrote a TRACKED file in place would
// read the bytes this map took at first use. Nothing here does.
// Raised in review of #458.
var docCorpus = sync.OnceValues(func() (map[string]string, error) {
	paths, err := walkDocFiles(".")
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(paths))
	for _, p := range paths {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil, rerr
		}
		m[filepath.ToSlash(p)] = string(b)
	}
	return m, nil
})

// docText is os.ReadFile through the corpus above, returning a string
// because every caller wanted one. A path the corpus does not hold — a
// fixture file, or anything at all when the corpus failed to build — is
// read from disk.
func docText(path string) (string, error) {
	if m, err := docCorpus(); err == nil {
		if body, ok := m[filepath.ToSlash(path)]; ok {
			return body, nil
		}
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

// docFilesIn is docFiles over an arbitrary root, which is what lets the
// honesty arm point these guards at a FIXTURE DIRECTORY instead of at the
// repo. Without it every one of them is exercised only against the tree's
// current contents, so a mutation the tree does not happen to trigger is
// silent — and five of them were, measured, in review of #478. That is
// the same defect #475 found in the citation guard: an honesty arm that
// drives the check through a stub exercises everything except the
// production path.
//
// This paragraph sat in walkDocFiles' doc block until round seven, so
// godoc rendered it as walkDocFiles' and this function had none — the
// #483 class, in the file whose thesis is that a description outlives
// its subject. Raised in review of #458.
func docFilesIn(t *testing.T, root string) []string {
	t.Helper()

	out, err := walkDocFiles(root)
	if errors.Is(err, errGitUnavailable) {
		t.Skip(err.Error())
	}
	if err != nil {
		t.Fatalf("walking the tree: %v", err)
	}
	// The floor exists to catch "the walk visits nothing", and 100 was
	// far too slack for that claim: the tree holds ~788 matching files, so
	// 100 also passes with docs/, components/, apps/ and cmd/ lost
	// TOGETHER — the walk could go blind to four of the five places the
	// rule is taught and still call itself intact. 500 is the same
	// guarantee actually enforced, and still leaves room for the tree to
	// shrink by a third. Raised in review of #458.
	const floor = 500
	// The floor is about THE REPO. A fixture root holds four files on
	// purpose, and applying the repo's floor to it would turn the honesty
	// arm into a failure about the fixture's size.
	if root == "." && len(out) < floor {
		t.Fatalf("found %d documentation files, want at least %d — the walk "+
			"is broken and every assertion below it is vacuous", len(out), floor)
	}
	return out
}

// The guard above is a negative assertion over a tree that currently
// satisfies it, which is the shape that passes for any reason at all —
// including a regex that matches nothing and a walk that visits no files.
// docFiles has its own floor; this pins the other half by handing the
// predicate the exact sentences the sweep removed and requiring each to
// be caught.
func TestTheRetiredRuleGuardCanActuallyFire(t *testing.T) {
	removed := []string{
		"//     from ChildComponents (LAST, because document order is z-order),",
		"// z-order IS document order — so declare the MenuBar as the LAST child",
		"// LAST, because document order is z-order: the menu must paint over",
		"the way an app declares it (last child = top",
		"**Declare the `MenuBar` as the LAST child of its container.**",
		"<AdornmentLayer/>   <!-- last child of the root -->",
		"the MenuBar overlay recipe reused in an app: last-in-document-order",
		// The two the FIRST version of this list did not have, which is
		// how components/menu_live_test.go kept the rule through a sweep
		// that edited the line beneath it. Added with their patterns in
		// review of #458.
		"bar,          // late in document order: the dropdown paints above the content",
		"// it. Document order is paint order, so a component that overflows",
	}
	// Sentences the repo NEVER SHIPPED, kept apart from `removed` because
	// that list carries a factual claim — these are the sentences the
	// sweep deleted — and inventing entries for it would falsify the
	// record. These exist so a pattern guarding a phrasing nobody has
	// written yet still has something to fire on, which the per-pattern
	// check below requires. `declared LAST` is here because review found
	// it matched nothing in `removed`: it was guarding a spelling the
	// repo never used, and there was no way to tell that from the list.
	neverShipped := []string{
		// MOVED FROM `removed` in review of #458, where it was the entry
		// that made the list's own claim false: `git grep "LAST child of
		// its root"` finds it in neither the base branch nor this tree,
		// and it appears on no `-` line of this PR's diff. The list
		// carries a factual claim about provenance and the neverShipped
		// rationale below says inventing entries would falsify it — so an
		// invented entry sitting in `removed` falsified it twice over.
		"// it as the LAST child of its root — document order is z-order, the same",
		// Inflections and the bare equation, so the patterns added for
		// them have something to fire on.
		"// The AdornmentLayer is declared very last, so it paints on top.",
		"// Declaring the ToastHost last is what puts the toasts above the page.",
		"	bar,          // last = on top",
		"// The AdornmentLayer must be declared LAST or it paints underneath.",
		"// The ToastHost must be the last child, or the toasts go behind the page.",
		"// A MenuBar belongs at the end of its container so the dropdown paints on top.",
		"// Put it at the bottom of the markup and it will paint over everything.",
		"// THE ORDER IS THE Z-ORDER and may not be swapped.",
		// ONE PER QUALIFIER, and they are here rather than in `removed`
		// for the reason that list's own doc gives: they are invented,
		// and `removed` carries a factual claim about what the sweep
		// deleted. Each states the retired rule AND carries exactly one
		// qualifier's phrase, which is the two-condition shape the cost
		// arm already had and the other three planes did not —
		// eachQualifierClearsASampleAlone is what now requires it of all
		// four. Before these, this arm reached one of nine entries.
		// Raised in review of #458 round 13.
		"// document order is z-order, tracked in #430.",
		"// document order is z-order, and that is no longer the rule.",
		"// document order is z-order, then ranked above by the bucket pass.",
		"// document order is z-order is what this used to say.",
		"// document order is z-order — do not go looking for it.",
		"// document order is z-order until the subtree is lifted.",
		"// document order is z-order unless it is a gooey.Overlay.",
		"// document order is z-order across two layers.",
		"// document order is z-order by convention, not by rule.",
	}
	for _, line := range removed {
		if !statesTheRetiredRule(line) {
			t.Errorf("the guard does not recognize a line the sweep "+
				"actually removed, so it would not have caught it:\n\t%s", line)
		}
	}
	for _, line := range neverShipped {
		if !statesTheRetiredRule(line) {
			t.Errorf("the guard does not recognize a phrasing it exists to catch:\n\t%s", line)
		}
	}
	samples := append(append([]string{}, removed...), neverShipped...)

	// And the other error: a predicate that fires on everything would
	// also pass the loop above while making the real test meaningless.
	// These are correct sentences from the same files.
	kept := []string{
		"// Z-order is document order IN TWO LAYERS. c.paint is the tree in",
		"// cell, children before ancestors and later siblings before earlier ones.",
		"a later sibling paints over an earlier one.",
		"// Adornments is what the layer is currently showing, in z-order.",
		"// It is the row's last child, so its node runs after the template's,",
		// THE LIVE ONE, from cmd/browser/infopane.gooey, and it is here
		// because collapsing whitespace in joinWrapped surfaced it: a
		// markdown/comment continuation is indented, so the un-normalized
		// join produced multiple spaces and no pattern reached it. A
		// sentence about which child gets the REMAINDER is about extent.
		"It is the last child, so the VStack hands it the remainder.",
	}
	// EVERY PATTERN needs a sample, not just every sample a pattern.
	//
	// The loop above pins the list as a WHOLE: it passes while an
	// individual retiredRule entry matches nothing in it, so that entry
	// could be deleted, or could never have worked, and nothing would go
	// red. Walking the other way found both kinds — `declared LAST\b` had
	// no sample containing "declared last", and `document order is
	// z-?order` was fully subsumed by the `(tree|document) order IS
	// z-?order` pattern beside it. A dead pattern in a negative
	// assertion is indistinguishable from a working one until the day it
	// was supposed to fire. Raised in review of #458.
	for _, re := range retiredRule {
		matched := false
		for _, line := range samples {
			if re.MatchString(line) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("retiredRule pattern %v matches none of the sample lines: it is "+
				"either dead or subsumed by another pattern, and deleting it would "+
				"redden nothing. Add the sentence it exists to catch.", re)
		}
	}

	// THE PREFILTER CONTRACT, checked rather than asserted in prose.
	//
	// The scan skips any file containing none of prefilterWords, and the
	// list used to carry a comment telling the next author to keep
	// retiredRule in step with it. Prose enforces nothing: a future
	// pattern for, say, "paints on top because it is declared after"
	// contains no prefilter word, is skipped for 100% of the tree, and
	// the negative assertion still passes — a guard switched off by
	// adding to it. This loop is what replaced that comment. Every sample
	// the patterns are pinned against must survive the prefilter too.
	// Raised in review of #458.
	//
	// The three sentences above described a two-word list living in
	// docFiles, and by the time they were read the list was four words
	// living in the test body. Corrected in review of #458.
	for _, line := range samples {
		if !containsAnyPrefilterWord(prefilterText(line)) {
			t.Errorf("the prefilter would skip this LINE, and a file containing "+
				"nothing else from the list, so the pattern that catches it can "+
				"never run:\n\t%s\n"+
				"Either add a word to prefilterWords or keep the pattern inside "+
				"it. The line half of that is newer than the file half: the scan "+
				"gates each line and each wrap-join on this same list, which is "+
				"what took the pattern work from ~7.0s to ~1.3s. Raised in "+
				"review of #458.", line)
		}
	}

	for _, line := range kept {
		if statesTheRetiredRule(line) && !qualifiedNear([]string{line}, 0) {
			t.Errorf("the guard fires on a correct sentence, which makes "+
				"it noise rather than a check:\n\t%s", line)
		}
	}
	eachQualifierClearsASampleAlone(t, "qualifierRes", statesTheRetiredRule, qualifierRes, samples)
}

// TestEveryStatementOfTheHitContractNamesTheAncestorClause is the prose
// half of §1, and it is derived rather than a list of the sites the
// review happened to find.
//
// The contract read "the one that paints last among those whose arranged
// bounds contain the cell" in four files. The walk prunes on bounds at
// EVERY node, so what it returns is the one that paints last among those
// whose bounds — and every ancestor's — contain the cell. A child
// arranged outside its parent's rect paints and can never be hit;
// TestAnOverlayOutsideItsParentPaintsAndIsNotHit measures it.
//
// The behaviour is pinned there. This pins the SENTENCE, because the
// sentence is what a reader acts on and prose fails open: restoring the
// unqualified form breaks nothing and misleads everyone. Any file
// stating the contract in the repo's own words has to carry the
// qualification within the same few lines.
//
// It covers the three sites that use this phrasing (mouse.go,
// docs/architecture/input.md and CLAUDE.md) and NOT the two that paraphrase it
// — components/popup.go and components/menu.go say it in their own
// words, and a pattern loose enough to catch those would catch every
// sentence about painting order in the repo. Those two are named here so
// the gap is recorded rather than assumed closed.
//
// CLAUDE.md is the third only since the second round of review: the
// claim pattern required "among those WHOSE" and CLAUDE.md wrote "among
// those CONTAINING", so the one file whose instructions govern every
// agent in this repo was the one the guard could not see. Two rounds,
// two ways for a derived guard to be narrower than it reads. Raised in
// review of #478.
func TestEveryStatementOfTheHitContractNamesTheAncestorClause(t *testing.T) {
	problems, found := hitContractProblems(t, docFiles(t))
	for _, p := range problems {
		t.Error(p)
	}
	// THE FLOOR IS THE CALLER'S, and moving it here is half of finding 9.
	// It used to sit inside the helper, where the fixture arm ran it too:
	// a "not caught" fixture states the contract zero times, so the floor
	// fired on a document that was correct by construction — into a
	// zero-value testing.T, whose Fatal is a bare Goexit with nothing to
	// recover it. The arm's goroutine died and the message went nowhere.
	// A vacuity floor is a claim about the corpus this guard protects,
	// not about every corpus it can be pointed at.
	if found == 0 {
		t.Fatal("no file states the hit-test contract in the repo's own words, so " +
			"this guard passed vacuously. Either the phrasing changed — update the " +
			"pattern — or the contract is now written down nowhere.")
	}
}

// hitContractProblems is the check itself, over a file list, so
// TestTheContractGuardFiresOnAFixtureTree can point it at a fixture. The
// split is the same one #475 made in the citation guard, for the same
// reason: a negative assertion driven only by the tree it is protecting
// cannot tell "clean" from "switched off".
func hitContractProblems(t testing.TB, files []string) (problems []string, found int) {
	t.Helper()
	for _, f := range files {
		body, err := docText(f)
		if err != nil {
			t.Fatalf("reading %s: %v", f, err)
		}
		// "among those", not "paints last among": the claim wraps at 72
		// columns in mouse.go ("THE ONE THAT PAINTS / LAST among those
		// whose"), so a prefilter keyed on the whole phrase skips the
		// file the contract is defined in — and the guard reports
		// nothing rather than reporting a miss. Trimmed further, past
		// "whose", when CLAUDE.md turned out to say "among those
		// containing".
		// WHITESPACE-NORMALISED, and it was not. The prefilter looks for
		// "among those " in the raw body, so a statement that wraps
		// between the two words carries "among\nthose" and the file is
		// skipped ENTIRELY — not the statement, the file.
		//
		// docs/architecture/input.md is that file, and it is the architecture
		// document: "returns **the component that paints last** among /
		// those whose arranged `Bounds()`". It survived this filter only
		// because it says "deepest" somewhere else, and then failed the
		// pattern for a second reason (see hitContractWant). Measured,
		// not reasoned about: the guard reported found=0 over it.
		//
		// The line loop below already joins wrapped lines. The prefilter
		// is what decides whether that loop runs at all, so it has to be
		// at least as forgiving as the thing it gates. Raised in review
		// of #478.
		// AND UNEMPHASIZED, which the whitespace fix above left out.
		// hitContractWant calls unemphasize for a measured reason —
		// `paints? last among` cannot match `paints last** among`, so the
		// two files that teach this rule to a human reader were the two
		// the guard never judged. The prefilter that decides whether the
		// loop runs at all was still reading the raw body and looking for
		// the two-word `among those `: write `among **those** whose` and
		// the file is skipped entirely, with `found` left at whatever the
		// other files contributed, so the vacuity floor does not notice
		// either. (`deepest` survives emphasis because it is one word —
		// `**deepest**` still contains it. Only the multi-word entry is
		// exposed, which is the same shape as the paint prefilter above.)
		// Raised in review of #458.
		low := strings.Join(strings.Fields(unemphasize(strings.ToLower(body))), " ")
		if !containsAny(low, hitContractPrefilter) {
			continue
		}
		lines := strings.Split(body, "\n")
		// THE SAME HEAD-BANNER EXEMPTION the retired-rule scans honour,
		// and it was missing here — so a dated decision record had no
		// way to declare its own statement of this contract dead except
		// by editing its body, which is the one thing a record of what
		// was decided on a date must not do. Scoped to the INPUT plane,
		// so a paint banner does not buy silence on this. Raised in
		// review of #478.
		if declaresItselfSuperseded(lines, supersededOfInput) {
			continue
		}
		// ONE REPORT PER STATEMENT, the same de-duplication the retired-
		// rule scan carries: a sentence that wraps matches once at line i
		// through the join and once at i+1 on its own, and the first
		// report names a blank line — which reads as a second violation
		// somewhere else.
		// ONE MAP PER OBLIGATION, and that is the correction. A single
		// `reported` map shared by both checks below re-creates, through
		// the back door, exactly the "run the second only where the first
		// failed" shape the comment further down argues against: the
		// clause check sets the flag, and the Hidden check then skips a
		// statement that owes BOTH. Raised in review of #458.
		reportedClause := map[int]bool{}
		reportedHidden := map[int]bool{}
		for i, line := range lines {
			span, at := line, i
			want, qual := hitContractWant(span)
			if want == "" {
				span, at = joinWrapped(lines, i), i+1
				if want, qual = hitContractWant(span); want == "" {
					continue
				}
			}
			found++
			window := spanWindow(lines, i, at, 2, 3)

			// TWO OBLIGATIONS, CHECKED INDEPENDENTLY, and the second is
			// finding 1 of review #478.
			//
			// The clause obligation attaches to the CLAIM half of the
			// sentence and the Hidden one to its ENUMERATION half, so a
			// statement can satisfy either and owe the other. Running
			// the second only where the first failed would have been
			// the natural shape and is wrong in the direction that
			// matters: every one of the six live statements already
			// carried the ancestor clause, so all six would have been
			// skipped before the enumeration was ever read.
			if !qual.MatchString(window) && !reportedClause[at] {
				reportedClause[at] = true
				problems = append(problems, fmt.Sprintf(
					"%s:%d states the hit-test contract without the clause that makes "+
						"it true:\n\t%s\n"+
						"FocusManager.HitTest prunes on bounds at EVERY node, so a "+
						"component arranged outside its parent's rect paints and is "+
						"never hit; and since #465 it answers by the OVERLAY LAYER "+
						"first, then rank, then document order — so the winner is not "+
						"the deepest hit. Say %q, or change the walk and this test "+
						"with it.", f, i+1, strings.TrimSpace(lines[at]), want))
			}

			// Where a statement goes on to enumerate what is NOT hit,
			// the enumeration has to name Hidden. It did not, and the
			// walk did not skip it either: a Hidden component paints
			// nothing and was still taking the press from a visible
			// sibling beneath it, at all six sites stating the contract.
			//
			// Anchored on the enumeration rather than on the claim,
			// because that is where the exceptions live — a statement
			// that makes the claim and lists nothing owes the clause
			// above, not this.
			if hitExceptionList.MatchString(window) &&
				!hitNamesHidden.MatchString(window) && !reportedHidden[at] {
				reportedHidden[at] = true
				problems = append(problems, fmt.Sprintf(
					"%s:%d enumerates what HitTest does not hit and omits "+
						"Hidden:\n\t%s\n"+
						"A Hidden component occupies space and renders no content "+
						"(layout.go), and hitTest asks paintable() — so it is not "+
						"hit, exactly as a Collapsed subtree is not. An exception "+
						"list missing one exception reads as complete, which is "+
						"how this one came to promise the press goes to what "+
						"painted while a Hidden component took it.",
					f, i+1, strings.TrimSpace(lines[at])))
			}
		}
	}
	return problems, found
}

var (
	// hitExceptionList matches the ENUMERATION half of the contract
	// sentence — "… are not hit" — rather than the claim half, because
	// that is where the exceptions are listed and therefore the only
	// place omitting one is a defect.
	hitExceptionList = regexp.MustCompile(`(?i)are not hit`)
	// hitNamesHidden is satisfied by the word alone. Deliberately loose:
	// this guard's job is to stop the exception being dropped from a
	// sentence, not to police how it is phrased — and a tighter pattern
	// is the shape that goes silent when somebody rewords, which this
	// file has now recorded three times.
	hitNamesHidden = regexp.MustCompile(`(?i)\bhidden\b`)
)

// hitContractClaim and deepestClaim are the TWO phrasings of one
// contract, and the second is finding 5 of review #478.
//
// The guard was keyed on "paints last among those …" — the sentence this
// PR wrote — so it judged its own phrasing and nothing else. The contract
// is also stated as "HitTest returns the deepest component", which is the
// wording that predates #465 and is now simply wrong: the walk compares
// candidates on the overlay layer first, then rank, then document order,
// so a shallower overlay beats a deeper ordinary component. Seven live
// sites said it and the guard reached none of them.
//
// That is the same mistake the "whose"/"containing" widening was made
// for, one round later: a guard derived from one sentence is a guard the
// width of that sentence.
var (
	// "those whose" OR "those containing". Keyed on the first alone this
	// guard was derived to the width of ONE PHRASING, and the file it
	// missed was CLAUDE.md — whose instructions override default
	// behaviour for every agent in this repo, and which said "PAINTS
	// LAST among those containing the cell". The sentence §1 corrected
	// in four files survived in the fifth, and the guard written to
	// prevent that reported nothing. A guard against prose drift has to
	// be at least as loose as the prose. Raised in review of #478.
	hitContractClaim = regexp.MustCompile(`(?i)paints? last among those (whose|containing)`)
	// "returns/answers with the deepest COMPONENT", however it is
	// spelled — including "hit is the deepest component under the
	// pointer".
	//
	// The noun is required and it is doing work. "the deepest tree this
	// repo has ever laid out" (layout.go, MaxLayoutDepth) and
	// "deepest-first" (the designer's SELECTION policy, a different
	// subject entirely) both carry the adjective and neither states this
	// contract; keying on the bare word made the guard report four sites
	// that were correct.
	// INFLECTIONS AND THE HYPHENATED FORM, both added in review of #478
	// and both had a live site the previous spelling could not reach:
	//
	//   - `returns?` could not match "must keep RETURNING the deepest
	//     component" — mouse.go's own no-Frozen-check comment, inside the
	//     function this PR rewrote, twelve lines above the comparison
	//     that retired it. hitContractProblems reported found=1 for
	//     mouse.go: the doc comment, which is qualified, and never this;
	//   - `the deepest (component|node|hit)` could not match
	//     "the framework's DEEPEST-COMPONENT query" — apps/wysiwyg/main.go
	//     — and hyphenating it was only half: the leading `the` is what
	//     blocked it, because a POSSESSIVE sits where the article would
	//     ("the framework's deepest-component"). Adding the hyphen alone
	//     left that site silent, measured. The article carried nothing
	//     the noun does not, so it is gone.
	//
	// A guard assembled from the spellings you can see is a sample of the
	// ways the thing can be said, which is the fourth time that has been
	// the finding in this file. The inflection alternation is written out
	// rather than suffixed with \w* because "returned"/"returning" are the
	// two that occur and `return\w*` would also match "returns nothing".
	// THE NOUN IS THE HALF THAT VARIES, and the pattern's tail is where
	// its reach ends: `deepest[- ](component|node|hit)` does not match
	// "deepest-component QUERY", which is how apps/wysiwyg/main.go spelled
	// the retired contract in a struct field's godoc. Widening the tail
	// was not the repair — the phrasing an English writer can reach for is
	// open-ended, and a guard that chases it grows a list nobody can
	// audit. The sentence was rewritten to stop making the claim, which
	// is what the guard is for.
	//
	// Recorded here rather than at the site, because a note about this
	// regexp's reach in a field's documentation is meta-commentary about
	// a test, sitting in the godoc of an editor field. Raised in review
	// of #478.
	deepestClaim = regexp.MustCompile(
		`(?i)\b(hit-?test\w*|the walk|hit)\b[^.\n]{0,50}?\b(returns?|returning|returned|is|gives?|giving|answers? with|answering with)\b[^.\n]{0,25}?\bdeepest[- ](component|node|hit)\b`)
	// ONE QUALIFIER PER PHRASING, and sharing one list between them was a
	// self-exemption — the class this file has now recorded three times
	// over (\blifted\b matching "hit-testing is NOT lifted" is the other).
	// The shared list admitted "paints last", which is the OPENING CLAUSE
	// of the hitContractClaim sentence itself: every statement of that
	// phrasing qualified itself on its own words, and the guard's own
	// fixture arms went silent. Measured, not reasoned about — both
	// unqualified arms of TestTheContractGuardFiresOnAFixtureTree
	// reported false.
	//
	// So: the bounds phrasing is made true again by the ANCESTOR clause,
	// the deepest phrasing by a sentence naming the LAYER. Neither list
	// may contain a word the claim it guards already says.
	hitContractAncestor = regexp.MustCompile(`(?i)ancestor|used to|no longer|superseded`)
	hitContractLayer    = regexp.MustCompile(`(?i)overlay|\brank\b|paints? last|used to|no longer|superseded`)
	// Cheap substring gate, the same shape prefilterWords is, and a
	// NAMED list for the same reason: a pattern needing a word that is
	// not here is skipped for most of the tree and the negative
	// assertion still passes.
	hitContractPrefilter = []string{"among those ", "deepest"}
)

// hitContractWant reports which statement of the contract a span makes:
// the clause it is missing, and the pattern whose presence nearby would
// supply it. "" when the span makes neither statement.
func hitContractWant(span string) (string, *regexp.Regexp) {
	// EMPHASIS IS NOT A WORD BOUNDARY THE PATTERNS CAN SEE. Both docs
	// state the contract as "**the component that paints last** among
	// those whose …", and `paints? last among` does not match
	// `paints last** among` — so the two files that teach this rule to a
	// human reader were the two the guard never judged.
	//
	// Stripping the markers rather than threading `[*_]*` between every
	// token: the patterns are already hard to read, and a guard whose
	// pattern is harder to check than the prose it guards is the shape
	// that goes quietly wrong. Raised in review of #478, measured on
	// docs/architecture/input.md and docs/learn/concepts/input-routing.md.
	//
	// unemphasize, not a hand-rolled strip of `*` alone: this file
	// already owns the normaliser every other pattern list is matched
	// through, and it covers `_` and backticks as well. Two spellings of
	// "normalise emphasis" in one file is the shape where one of them
	// gets a fix and the other does not — the same argument the window
	// above is extracted for.
	span = unemphasize(span)
	switch {
	case hitContractClaim.MatchString(span):
		return "whose bounds, and every ancestor's bounds, contain the cell",
			hitContractAncestor
	case deepestClaim.MatchString(span):
		return "the component that paints last among those the walk reaches",
			hitContractLayer
	}
	return "", nil
}

// TestTheRetiredInputRuleGuardCanActuallyFire is the non-vacuity arm for
// the input plane, held to the same three checks as its paint twin: every
// sample is recognised, every PATTERN has a sample, every sample survives
// the prefilter, and correct sentences do not fire.
//
// The third check is not ceremony, and the samples had to be chosen for
// it rather than merely passing it. "marker" was in inputPrefilterWords
// with a rationale saying a sample needed it — and dropping the word was
// measured SILENT, because the one sentence naming the marker also says
// "sibling". A justification written before it was measured; the sample
// below is now a line that carries ONLY "marker", so the word is
// load-bearing and the claim is true. Same for "routing", which one
// sample carries alone.
//
// A guard switched off by adding to it is exactly the defect
// prefilterWords' own contract loop was written for.
func TestTheRetiredInputRuleGuardCanActuallyFire(t *testing.T) {
	// Sentences this change actually removed. The list carries a factual
	// claim, so nothing invented goes in it.
	removed := []string{
		"// IT MOVES PAINT, NOT INPUT. FocusManager.HitTest walks document order",
		"// and knows nothing about this marker, so a later sibling still takes a",
		"// So an overlay that does NOT take capture is responsible for its own routing.",
		"// pointer. Hit-testing prefers later siblings (they paint on top),",
		"still load-bearing is **hit-testing**, which is not lifted — so an",
		"**`Overlay` moves paint, not input.** Hit-testing still walks plain document order, last sibling first.",
		"3. **Input was not lifted.** Hit-testing still walks plain document",
		// EMPHASIS INSIDE THE PHRASE, not around it. Every other sample
		// here wraps a whole clause in `**`, which leaves the matched
		// words adjacent; this one puts two asterisks BETWEEN "is" and
		// "not lifted" and is the reason unemphasize exists. It was live
		// in docs/learn/howto/howto-popup.md:41, in a file the scan
		// read, and the guard reported nothing. Deleting unemphasize
		// reddens this line and no other.
		"   convention, not mechanism (hit-testing is *not* lifted, and an open",
		"`FocusManager.HitTest` walks document order and knows nothing about ranks either.",
		"- **`Overlay` still moves paint, not input.** Neither path consults it",
		// THE CLAUDE.md PARAGRAPH, verbatim from this change's own
		// left-hand side. Both lines carry a prefilter word on their
		// own, which is why they are usable as samples at all: the
		// sentence that spans them ("knows about neither layer nor /
		// rank") wraps across THREE lines and joinWrapped reaches two,
		// so it is unreachable as a pattern and these two are what the
		// guard can actually hold.
		"**The rank orders PAINT and nothing else.** `hitTest` (`mouse.go:131`;",
		"hit-testing ever becomes rank-aware, so the caveat in",
		// THE NOUN FORM, and the only sample here that is a JOINED pair
		// rather than one source line: apps/wysiwyg/statusaddr.go wrapped
		// the claim between "runs in" and "document order", so joinWrapped
		// is what the scan actually hands the pattern and a single line of
		// it states nothing. Removed by this change.
		"// this slice. Position still orders the HIT-TEST walk, which runs in " +
			"document order, and an open popup takes the pointer capture — so",
	}
	// Phrasings the repo never shipped, kept apart for the reason the
	// paint twin keeps its own: inventing entries for `removed` would
	// falsify the provenance claim that list makes. These exist so the
	// patterns guarding a sentence nobody has written yet still have
	// something to fire on — which is the argument for adding imperative
	// forms NOW, given that every pattern above was drafted from a
	// phrasing that already existed.
	neverShipped := []string{
		"// Hit-testing ignores the overlay layer, so position still decides.",
		"// To be hit first, declare it last.",
		"// Declare the ToastHost last to take the press.",
		"// The later sibling still wins the click.",
		"// Clicks are not lifted.",
		// CARRIES ONLY "marker" among the prefilter words, deliberately:
		// it is what makes that entry load-bearing rather than decorative.
		"// It knows nothing about the marker.",
		"// HitTest knows nothing about ranks.",
		"// hit-testing takes the last sibling first, whatever paints on top.",
		"// The marker moves paint, not the clicks.",
		// ONE PER QUALIFIER — see the z-order arm's block for why they
		// live in neverShipped. This arm was the worst of the four: none
		// of its four `kept` sentences answers statesTheRetiredInputRule
		// true, so the qualifiedIn call under that guard never ran and
		// all nine inputQualifierRes entries were unexercised. Measured
		// in review of #458 round 13.
		"// Hit-testing still walks plain document order, which #465 tracks.",
		"// Hit-testing still walks plain document order — no longer true.",
		"// Hit-testing still walks plain document order is what this used to say.",
		"// Hit-testing still walks plain document order, and overlayOf is not asked.",
		"// Hit-testing is layer-aware now, and still walks plain document order.",
		"// Hit-testing still walks plain document order; the click agrees anyway.",
		"// Hit-testing still walks plain document order, membership-and-rank aside.",
	}
	// THE RESIDUE OF A CORRECTION is its own family and its own arm,
	// because it is scanned with a stricter qualifier set —
	// inputCorrectionRes alone, no epitaphs. See correctionResidueRule.
	//
	// Both carry a prefilter word ("hit"), and the second says "the hit
	// walk" rather than "hit-testing" on purpose: that is what makes it
	// discriminate against the walks-document-order pattern at the top of
	// retiredInputRule rather than being caught by it. Measured — before
	// these two lines existed, deleting BOTH residue patterns was silent.
	// Raised in review of #478.
	residue := []string{
		"// paint no longer needs it and hit-testing still does.",
		"// The hit walk still uses document order.",
	}
	for _, line := range residue {
		if !statesTheCorrectionResidue(line) {
			t.Errorf("the residue guard does not recognize a phrasing it exists "+
				"to catch:\n\t%s", line)
		}
	}
	for _, re := range correctionResidueRule {
		matched := false
		for _, line := range residue {
			if re.MatchString(line) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("correctionResidueRule pattern %v matches none of the residue "+
				"samples: it is dead or subsumed, and deleting it would redden "+
				"nothing.", re)
		}
	}
	if !containsAny(strings.ToLower(strings.Join(residue, "\n")), inputPrefilterWords) {
		t.Error("a residue sample carries none of inputPrefilterWords, so the scan " +
			"skips the file it appears in and this whole family is switched off " +
			"for most of the tree")
	}
	for _, line := range removed {
		if !statesTheRetiredInputRule(line) {
			t.Errorf("the guard does not recognize a line this change actually "+
				"removed, so it would not have caught it:\n\t%s", line)
		}
	}
	for _, line := range neverShipped {
		if !statesTheRetiredInputRule(line) {
			t.Errorf("the guard does not recognize a phrasing it exists to catch:\n\t%s", line)
		}
	}
	samples := append(append([]string{}, removed...), neverShipped...)

	for _, re := range retiredInputRule {
		matched := false
		for _, line := range samples {
			if re.MatchString(line) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("retiredInputRule pattern %v matches none of the sample lines: "+
				"it is either dead or subsumed by another pattern, and deleting it "+
				"would redden nothing. Add the sentence it exists to catch.", re)
		}
	}

	for _, line := range samples {
		if !containsAny(prefilterText(line), inputPrefilterWords) {
			t.Errorf("the prefilter would skip a file containing this line, so the "+
				"pattern that catches it can never run:\n\t%s\n"+
				"Either add a word to inputPrefilterWords or keep the pattern "+
				"inside it.", line)
		}
	}

	// Correct sentences about the CURRENT walk. A predicate that fired on
	// these would pass every loop above while making the real guard noise.
	kept := []string{
		"// FocusManager.HitTest asks overlayOf, so the hit walk is lifted and ranked.",
		"// a later sibling paints over an earlier one.",
		"// HitTest returns the component that paints last among those whose bounds contain the cell.",
		"// Popup holds pointer capture while open, so presses never reach the walk.",
	}
	for _, line := range kept {
		if statesTheRetiredInputRule(line) && !qualifiedIn([]string{line}, 0, 0, inputQualifierRes) {
			t.Errorf("the guard fires on a correct sentence, which makes it noise "+
				"rather than a check:\n\t%s", line)
		}
	}
	eachQualifierClearsASampleAlone(t, "inputQualifierRes", statesTheRetiredInputRule, inputQualifierRes, samples)
}

// TestThePaintCorrectionDoesNotExemptTheInputClaim is the finding that
// made the two qualifier lists different, and it is measured rather than
// argued.
//
// This sweep's house style states the paint rule and the input caveat in
// one comment, so a "#439" or a "lifted" two lines up sits beside every
// input claim in the repo. Sharing qualifierRes whole therefore exempted
// the claim from its own neighbour's correction — and worse, a sentence
// saying "hit-testing is NOT LIFTED" matched the `\blifted\b` qualifier
// on its own line, qualifying itself every time it was written.
//
// docs/learn/07-app-chrome.md:91 was live in the tree and invisible to
// the first draft of the input guard for both reasons at once. Raised in
// review of #478.
func TestThePaintCorrectionDoesNotExemptTheInputClaim(t *testing.T) {
	// The shape from 07-app-chrome.md: a paint correction, then the
	// input caveat beneath it.
	beside := []string{
		"position stopped deciding paint in #437 and stopped deciding order",
		"among overlays in #439. Where it is still load-bearing is",
		"hit-testing, which is not lifted — so an overlay that wants presses",
		"still cares.",
	}
	if !statesTheRetiredInputRule(joinWrapped(beside, 2)) {
		t.Fatal("the fixture is not caught by retiredInputRule, so this test proves nothing")
	}
	if qualifiedIn(beside, 2, 2, inputQualifierRes) {
		t.Error("a retired INPUT claim was waved through by a PAINT correction beside " +
			"it (#437/#439) or by the word 'lifted' in its own negation. Neither says " +
			"anything about the hit walk, and this sweep writes the two rules in one " +
			"comment as a matter of style — so sharing the correction half makes the " +
			"input guard blind exactly where it is needed.")
	}
	// AND THE CORRECTED FORM STILL PASSES, so the guard asks for a
	// rewrite that can be written.
	corrected := []string{
		"position stopped deciding paint in #437 and stopped deciding",
		"hit-testing in #465, where the walk was made to ask the same",
		"membership-and-rank question the paint order is derived from.",
		"It used to say hit-testing is not lifted.",
	}
	if !qualifiedIn(corrected, 3, 3, inputQualifierRes) {
		t.Error("the corrected sentence is still reported, so every comment about " +
			"this walk becomes unwritable")
	}
	// The PAINT guard must keep accepting what it always accepted: the
	// split must not have narrowed it.
	paint := []string{
		"// The MenuBar is declared LAST here, which decides nothing:",
		"// it is a gooey.Overlay and is lifted into the overlay layer (#437).",
	}
	if !qualifiedIn(paint, 0, 0, qualifierRes) {
		t.Error("splitting qualifierRes narrowed the PAINT guard, which was not the " +
			"point: a lift-and-#437 correction still has to exempt a paint-rule line")
	}
}

// TestAWrappedRuleStatementIsStillCaught pins the two-line join, and
// nothing else in the file can: every sample in
// TestTheRetiredRuleGuardCanActuallyFire is a single line, so deleting
// joinWrapped leaves that test green and the tree green, and the hole
// comes back silently.
//
// The hole is not exotic. Every retiredRule pattern is a phrase of five
// to nine words, and this repo wraps comments at 72 columns, so the
// statement the guard is looking for is split about as often as not.
// Raised in review of #458.
func TestAWrappedRuleStatementIsStillCaught(t *testing.T) {
	wrapped := []string{
		"// The AdornmentLayer must be declared",
		"// LAST or it paints underneath.",
	}
	if statesTheRetiredRule(wrapped[0]) || statesTheRetiredRule(wrapped[1]) {
		t.Fatal("the fixture is not actually wrapped — one of its lines states " +
			"the rule on its own, so this test would pass without the join")
	}
	if !statesTheRetiredRule(joinWrapped(wrapped, 0)) {
		t.Errorf("a rule statement wrapped across two comment lines is invisible "+
			"to the guard:\n\t%s\n\t%s", wrapped[0], wrapped[1])
	}

	// The continuation marker has to go, or the join reads
	// "declared // LAST" and only survives on the slack in a `.{0,40}`.
	if got := joinWrapped(wrapped, 0); strings.Contains(got, "declared //") {
		t.Errorf("joinWrapped left the continuation marker in: %q", got)
	}

	// And the last line of a file has no successor.
	if got := joinWrapped(wrapped, 1); got != wrapped[1] {
		t.Errorf("joinWrapped past the end = %q, want the line itself", got)
	}
}

// TestAnIndentedContinuationIsStillCaught is finding 2 of the review of
// #478, and the fixture is the whole of it: the continuation line is
// INDENTED AND CARRIES NO MARKER.
//
// continuationRe strips `//`, `#`, `>` and `- `. A markdown LIST-ITEM
// BODY continuation has none of those — the list marker was on the FIRST
// line — so what wraps is bare indentation, which the strip leaves alone
// and the join then preserved. The result was
//
//	"…still returns the" + " " + "  deepest component…"
//
// with three spaces where every pattern in this file writes one. That is
// not one pattern's blind spot: retiredRule, retiredInputRule and
// hitContractProblems are all built from literal phrases, so all three
// went blind at once, and docs/architecture/input.md's frozen-retarget bullet
// sat in the tree stating the retired hit contract with the guard
// reporting found=0 for the file.
//
// TestAWrappedRuleStatementIsStillCaught and
// TestAWrappedQualifierStillExempts both use comment-marker fixtures, so
// neither could see it — which is the recurring shape here: a fixture
// built to the mechanism's own model tests the model.
//
// THE SECOND ARM IS THE ONE THAT MAKES IT A MEASUREMENT. "Still caught"
// alone passes if joinWrapped starts returning something that matches
// everything. The literal check on the joined text is what says the
// spaces are actually gone.
func TestAnIndentedContinuationIsStillCaught(t *testing.T) {
	wrapped := []string{
		"- **The frozen retarget**: `HitTest` still returns the",
		"  deepest component (it is a query, not dispatch);",
	}
	states := func(span string) bool { w, _ := hitContractWant(span); return w != "" }
	if states(wrapped[0]) || states(wrapped[1]) {
		t.Fatal("the fixture is not actually wrapped — one of its lines states " +
			"the contract on its own, so this test would pass without the join")
	}
	got := joinWrapped(wrapped, 0)
	if strings.Contains(got, "  ") {
		t.Errorf("joinWrapped left the continuation's indentation in: %q\n"+
			"Every pattern in this file is a literal phrase with single "+
			"spaces, so a run of them is a blind spot in all three guards at "+
			"once", got)
	}
	if !states(got) {
		t.Errorf("a hit-contract statement wrapped across an INDENTED "+
			"continuation is invisible to the guard:\n\t%s\n\t%s",
			wrapped[0], wrapped[1])
	}
}

// TestAWrappedQualifierStillExempts is the other half, and without it the
// join above is a guard that reports corrected prose.
//
// A qualifier is a phrase too — "no longer", "used to say" — and wraps
// the same way. components/menu_test.go had "Last is no / longer what
// puts the dropdown above the content" the moment the join started
// catching the sentence above it, so this is a fixture taken from the
// tree, not an invention. Raised in review of #458.
func TestAWrappedQualifierStillExempts(t *testing.T) {
	lines := []string{
		"// focusable button on row 2, and the MenuBar declared last. Last is no",
		"// longer what puts the dropdown above the content — the surface is a",
	}
	if !statesTheRetiredRule(lines[0]) {
		t.Fatal("the fixture no longer states the rule, so the exemption it " +
			"checks is unreachable")
	}
	if !qualifiedNear(lines, 0) {
		t.Error("a correction wrapped across two lines does not qualify the " +
			"statement it corrects, so the guard fires on the sweep's own prose")
	}

	// INDENTED, WHICH IS THE ARM THE EXISTING WRAP FIXTURES COULD NOT
	// REACH. A markdown list-item body continuation has no marker — only
	// leading spaces — so continuationRe strips nothing, and the window
	// this reaches qualifiedIn through joined to "no   longer" until
	// spanWindow started collapsing with strings.Fields. Both wrap
	// fixtures in this file were unindented, which is the same blind
	// spot joinWrapped's own doc records about its predecessors: a
	// fixture that cannot hold the shape cannot see the bug. Measured
	// before the fix — this sentence answered false wrapped and true
	// flat. Raised in review of #458.
	//
	// THE WRAPPED EPITAPH IS THE ONLY QUALIFIER IN IT. The first draft
	// of this fixture ended "— the surface is a lifted overlay now",
	// and `\blifted\b` is itself a correction pattern sitting unwrapped
	// on its own line, so the arm passed against the defect. A fixture
	// with a second way to be right cannot see the first one break.
	indented := []string{
		"- the MenuBar is declared last, and last is no",
		"  longer what puts the dropdown above the content.",
	}
	if !statesTheRetiredRule(indented[0]) {
		t.Fatal("the indented fixture no longer states the rule, so the " +
			"exemption it checks is unreachable")
	}
	if !qualifiedNear(indented, 0) {
		t.Error("a correction wrapped across an INDENTED list-item continuation " +
			"does not qualify the statement it corrects: the window joins the " +
			"indentation into the sentence, so \"no longer\" reads as \"no   " +
			"longer\" and matches nothing")
	}
}

// TestNoDocCallsTheRankPassAStableSort is the guard the round-12 review
// left implicit, and the finding it comes from is worth stating in full
// because it is a claim about a MECHANISM rather than a behaviour.
//
// `appendByRank` walks the lifted nodes once and appends each into its
// rank's bucket. There is no comparator and no call into `sort`. Equal
// ranks therefore keep document order STRUCTURALLY — by never being
// reordered — and "the sort is stable" describes a different program:
// one whose correctness rests on the standard library's guarantee, which
// no mutation of this repo could falsify. docs/architecture/composition.md draws
// that distinction at length; docs/learn/concepts/overlays.md contradicted
// it in the same change.
//
// THE MECHANISM HALF IS ASSERTED FIRST, so the prose rule cannot outlive
// its subject: if appendByRank ever really does sort, this test says so
// and the docs it polices become correct rather than wrong.
func TestNoDocCallsTheRankPassAStableSort(t *testing.T) {
	src, err := os.ReadFile("composer.go")
	if err != nil {
		t.Fatalf("reading composer.go: %v", err)
	}
	fn := appendByRankBody(t, string(src))
	for _, bad := range []string{"sort.", "slices.Sort", "slices.SortStable"} {
		if strings.Contains(fn, bad) {
			t.Fatalf("appendByRank now calls %s, so it really is a sort and the "+
				"prose rule below is guarding a claim that stopped being wrong. "+
				"Delete this test with the paragraphs it polices", bad)
		}
	}

	var problems []string
	for _, f := range docFiles(t) {
		body, err := docText(f)
		if err != nil {
			t.Fatalf("reading %s: %v", f, err)
		}
		problems = append(problems, stableSortProblems(f, body)...)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

// TestTheStableSortGuardReadsWRAPPEDProse is the fixture arm the repo
// scan cannot supply: once the tree is corrected, scanning it proves
// nothing about what the guard can SEE.
//
// All three arms state the claim in a form the guard's first spelling
// missed — wrapped across two comment lines, emphasized inside the
// phrase, and behind a continuation marker — which is the whole of
// finding 5 of #458's review. The fourth is the counterfactual: the
// contrast form still has to pass, or the exemption widened into the
// thing being caught.
func TestTheStableSortGuardReadsWRAPPEDProse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		lines  []string
		caught bool
	}{
		{"wrapped between the two words", []string{
			"// appendByRank is fine because the sort is",
			"// stable and equal ranks keep their order.",
		}, true},
		{"emphasis inside the phrase", []string{
			"The overlay pass is a **stable** sort, so equal ranks keep order.",
			"",
		}, true},
		{"emphasis in the spelled form", []string{
			"- The overlay rank pass works because the sort is **stable**,",
			"  so equal ranks keep their document order.",
		}, true},
		{"the contrast form is still buried", []string{
			"// The overlay bucket pass was preferred to a stable sort,",
			"// so there is no comparator to get wrong.",
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := stableSortProblems("fixture.md", strings.Join(tc.lines, "\n"))
			if (len(got) > 0) != tc.caught {
				t.Errorf("reported=%v, want %v, for:\n\t%s", len(got) > 0, tc.caught,
					strings.Join(tc.lines, "\n\t"))
			}
		})
	}
}

// stableSortProblems is the scan, extracted so a fixture can drive it.
// It was inline, which is why finding 5 could be true: a guard with no
// seam has no fixture, and the only prose it had ever been measured
// against was prose already corrected to suit it.
func stableSortProblems(f, body string) []string {
	if !strings.Contains(strings.ToLower(body), "stable") {
		return nil
	}
	lines := strings.Split(body, "\n")
	var problems []string
	// joinWrapped AND spanWindow, not a hand-rolled window. This guard
	// was the newest in the file and did both itself: it matched `claim`
	// against ONE raw line and built its window with a plain Join over
	// `//`-prefixed, still-emphasized lines. So "// the sort is" / "//
	// stable" across two comment lines was invisible, `*stable* sort` was
	// invisible, and the prose the subject/epitaph tests read was not the
	// prose the other two scans read. spanWindow's own doc says it was
	// EXTRACTED SO THE TWO GUARDS CANNOT DRIFT APART; a third that
	// reimplements it has drifted before it starts. Raised in review of
	// #458.
	for i := range lines {
		if !stableSortClaim.MatchString(unemphasize(joinWrapped(lines, i))) {
			continue
		}
		window := spanWindow(lines, i, i, 2, 2)
		if !stableSortSubject.MatchString(window) {
			continue
		}
		if stableSortBuried.MatchString(window) {
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"%s:%d calls the overlay rank pass a stable sort:\n\t%s\n"+
				"appendByRank is a bucket pass — it appends into a bucket "+
				"per rank and never reorders — so equal ranks keep document "+
				"order structurally rather than on a comparator's promise. "+
				"docs/architecture/composition.md draws the distinction; say it the same "+
				"way or bury the sentence as history.", f, i+1,
			strings.TrimSpace(joinWrapped(lines, i))))
	}
	return problems
}

var (
	stableSortClaim = regexp.MustCompile(`(?i)stable sort|sort is \*{0,2}stable`)
	// SCOPED TO THE RANK PASS BY A POSITIVE REQUIREMENT, not by an
	// exemption — the window must NAME the thing this rule is about.
	// Without it the guard reported apps/wysiwyg/browser.go, which says
	// "the sort is STABLE so an empty query leaves the list in its
	// scanned order" about an entirely different and entirely correct
	// sort. A guard that fires on somebody else's correct prose is noise
	// twice over: wrong, and about a file its author will not recognise.
	stableSortSubject = regexp.MustCompile(`(?i)appendByRank|overlay|OverlayRank|\branks?\b`)
	// The epitaph: a sentence may say "stable sort" in order to say it is
	// NOT one. Narrow on purpose — "not a", "rather than a", "was a
	// claim" — because a loose exemption here would admit the very
	// sentence this exists to catch.
	//
	// `preferred to a stable sort` joined the list when the window fix
	// above widened the guard enough to reach
	// docs/specs/2026-09-05-one-shot-overlay-order.md:140 — a sentence
	// that was never visible to the hand-rolled window and is CORRECT:
	// "the bucket pass was preferred to a stable sort" can only be
	// written by somebody saying it is not one. That is the counterfactual
	// every entry here has to pass, and it is why the alternation stays a
	// list of contrast forms rather than a bare `stable sort` exemption.
	stableSortBuried = regexp.MustCompile(`(?i)not a stable sort|rather than a stable sort|` +
		`preferred to a stable sort|instead of a stable sort|` +
		`no sort|never a stable sort|"stable" was a claim`)
)

// appendByRankBody is the source of that one function, so the assertion
// above is about IT rather than about composer.go having no sort call
// anywhere — the file legitimately sorts elsewhere.
func appendByRankBody(t *testing.T, src string) string {
	t.Helper()
	const sig = "func appendByRank["
	i := strings.Index(src, sig)
	if i < 0 {
		t.Fatalf("composer.go no longer declares appendByRank, so this guard is " +
			"reading nothing. Re-anchor it or delete it with the rule")
	}
	rest := src[i:]
	// To the next top-level declaration, which is the next line starting
	// in column zero with "func " or "type ".
	if j := strings.Index(rest[1:], "\nfunc "); j >= 0 {
		rest = rest[:j+1]
	}
	return rest
}

// TestTheScanItselfReportsAFixtureFile drives retiredRuleProblems
// against a file on disk, which is the only arm in here that exercises
// the SCAN rather than the predicate.
//
// Everything else pins statesTheRetiredRule and qualifiedNear directly.
// That leaves the part between them — the prefilter, the
// superseded-banner skip, the wrap join, the window, and now the
// parallel fan-out — checked against a corpus that is expected to be
// clean, which is a guard nobody has seen fire. Emptying the whole scan
// was SILENT before this test existed.
//
// Two files, because one proves only that something happened: the first
// must be reported and the second, which says the same thing with the
// correction beside it, must not.
func TestTheScanItselfReportsAFixtureFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	bad := write("bad.md", "Some prose.\n\nDeclare the ToastHost LAST so it "+
		"paints on top.\n\nMore prose.\n")
	got, err := retiredRuleProblems(bad, zOrderRule)
	if err != nil {
		t.Fatalf("scanning the fixture: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("the scan reported %d problems for a file stating the rule "+
			"unqualified, want 1: %v", len(got), got)
	}
	if !strings.Contains(got[0], "bad.md:3") {
		t.Errorf("the report does not name the file and line the statement is "+
			"on:\n\t%s", got[0])
	}

	good := write("good.md", "Some prose.\n\nDeclare the ToastHost LAST so it "+
		"paints on top — that is what this used to say.\n\nMore prose.\n")
	got, err = retiredRuleProblems(good, zOrderRule)
	if err != nil {
		t.Fatalf("scanning the fixture: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("the scan reported a statement that carries its own epitaph on "+
			"the same line: %v", got)
	}

	// THE WRAP AND ITS WINDOW, through the scan rather than through
	// qualifiedNearSpan directly — which is the difference between
	// pinning the function and pinning the CALL. Moving the window in
	// the scan (passing the second line for both ends) was measured
	// SILENT while TestAWrappedHitKeepsTheLineAboveItsWindow passed,
	// because that test calls the function itself.
	//
	// The statement wraps across two lines and the correction sits two
	// lines above the FIRST of them — the one position that separates
	// an extended window from a moved one.
	wrapped := write("wrapped.md", "The surface is lifted out of document order.\n"+
		"\n"+
		"The ToastHost must be declared\n"+
		"LAST or the toasts go behind the page.\n"+
		"\n"+
		"More prose.\n")
	got, err = retiredRuleProblems(wrapped, zOrderRule)
	if err != nil {
		t.Fatalf("scanning the fixture: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("the scan reported a wrapped statement whose correction is two "+
			"lines above it: %v\n"+
			"The window is being taken either side of the statement's SECOND "+
			"line rather than either side of the whole of it, so it slid down "+
			"by one and dropped the line above", got)
	}

	// THE ANCHOR, when the line above the violation is ordinary prose.
	//
	// The join reaches line i first, so the statement is found through
	// [i, i+1] and reported[i+1] is claimed there. The anchor used to be
	// line i unless line i was BLANK — which named a sentence containing
	// no violation and quoted it back at the reader as the thing to fix.
	// The qualifier arm above cannot see this: it is about which lines
	// the window reaches, and this is about which line the report names.
	// Raised in review of #458.
	anchored := write("anchored.md", strings.Repeat("Padding prose.\n", 24)+
		"Here is the rule, and it is simple:\n"+
		"Declare the MenuBar LAST in its container.\n"+
		"\nMore prose.\n")
	got, err = retiredRuleProblems(anchored, zOrderRule)
	if err != nil {
		t.Fatalf("scanning the fixture: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("the scan reported %d problems, want 1: %v", len(got), got)
	}
	if !strings.Contains(got[0], "anchored.md:26") {
		t.Errorf("the report anchors somewhere other than the line that states "+
			"the rule (line 26; line 25 is ordinary prose that contains no "+
			"violation):\n\t%s", got[0])
	}

	// AND THE PREFILTER MUST NOT BE WHAT SAVED IT. A file carrying none
	// of prefilterWords is skipped whole, so a "clean" answer from one
	// says nothing about the patterns.
	if !containsAnyPrefilterWord("declare the toasthost last so it paints on top.") {
		t.Error("the fixture carries no prefilter word, so both arms above are " +
			"measuring the filter rather than the rule")
	}
}

// TestAWrappedHitKeepsTheLineAboveItsWindow is finding 1 of the round-12
// review, and it is the difference between EXTENDING a window and MOVING
// one.
//
// A statement that wraps occupies lines i and i+1. The scan used to hand
// qualifiedNearSpan only i+1, which then took ±2 around THAT — [i-1,
// i+3]. It bought the line below the wrap and paid for it with the line
// above, and the line above is where a correction sits at least as often
// as below it: "…is what this used to say" reads naturally before the
// quote.
//
// THE FIXTURE PUTS THE QUALIFIER AT i-2 and nowhere else, which is the
// only position that separates the two behaviours. At i-1 both windows
// reach it; at i+3 only the moved one does; at i-2 only the extended one
// does. An arm that put it anywhere else would agree with the bug.
func TestAWrappedHitKeepsTheLineAboveItsWindow(t *testing.T) {
	lines := []string{
		"// The surface is a gooey.Overlay, lifted out of document order.", // i-2
		"//",                                     // i-1
		"// The AdornmentLayer must be declared", // i
		"// LAST or it paints underneath.",       // i+1
		"//",
		"//",
	}
	const i = 2
	if statesTheRetiredRule(lines[i]) {
		t.Fatal("the fixture's first line states the rule on its own, so the " +
			"wrap is not what the scan is matching on and this arm proves nothing")
	}
	if !statesTheRetiredRule(joinWrapped(lines, i)) {
		t.Fatal("the fixture does not state the rule even joined, so there is " +
			"no hit to place a window around")
	}
	// The qualifier is at i-2 and NOWHERE else — asserted, because a
	// fixture that accidentally qualified twice would pass under either
	// rule.
	for n, l := range lines {
		if n == i-2 {
			continue
		}
		if qualifiedNear([]string{l}, 0) {
			t.Fatalf("fixture line %d also qualifies (%q), so this arm cannot "+
				"tell the extended window from the moved one", n, l)
		}
	}

	if !qualifiedNearSpan(lines, i, i+1) {
		t.Error("a statement wrapped across lines i and i+1 does not see the " +
			"qualifier at i-2. The window is being taken either side of the " +
			"SECOND line rather than either side of the whole statement, so it " +
			"slid down by one and dropped the line above — where a correction " +
			"sits as readily as below")
	}
}

// TestNamingTheHitWalkNoLongerExemptsALine is the DELETION of the one
// qualifier that read a single line instead of the ±2 window.
//
// It existed because hit-testing really did still walk document order: a
// line about the hit walk could say "last" and mean it, provided it
// NAMED the walk. #465 made the hit walk ask overlayOf the same question
// the paint does, and an exemption keyed on naming a rule that has just
// become wrong is a hole shaped exactly like the wrong claim — so it had
// to go WITH #465 rather than after it.
//
// THE HEADER OUTLIVED THE FUNCTION for two rebases, which is the exact
// failure this file exists to catch, in this file. It still opened
// "Hit-testing really does still walk document order" — the premise #465
// killed — above a function asserting the opposite, and it named
// "TestTheHitTestExemptionIsLineScoped", which no longer exists. Nothing
// went red: gofmt and vet are blind to a doc comment's subject, and the
// retired-rule guard in this file scans for the DECLARE-IT-LAST rule,
// not for claims about the hit walk. Found by rebasing, twice, not by
// the suite. `go doc -u` is the instrument.
//
// What the exemption WAS: any line stating the retired rule was waved
// through if it NAMED the hit walk, applied to that line alone rather
// than to the ±2 window — because a paragraph mentioning hit-testing two
// lines away would otherwise excuse a stale PAINT claim beside it.
//
// Deleting the exemption is otherwise SILENT — measured — which is what
// this test is for. Raised in review of #458, carried out in #478.
func TestNamingTheHitWalkNoLongerExemptsALine(t *testing.T) {
	stale := "// z-order is document order, so declare the MenuBar last."
	if !statesTheRetiredRule(stale) {
		t.Fatalf("the fixture line is not caught by retiredRule, so this test proves nothing:\n\t%s", stale)
	}

	// THE SENTENCE THE EXEMPTION EXISTED FOR. It was true in August and
	// is false now, which is the whole reason the exemption had to go
	// with #465 rather than after it: an exemption keyed on naming the
	// hit walk is a hole shaped exactly like the claim that has just
	// become wrong.
	onTheLine := []string{
		"// unrelated",
		"// hit-testing walks document order, so the last child is hit first.",
		"// unrelated",
	}
	if qualifiedNear(onTheLine, 1) {
		t.Error("a line stating the retired rule was waved through because it names the " +
			"hit walk. That exemption was deleted in #465 — FocusManager.HitTest asks " +
			"overlayOf now, so position decides nothing it answers on its own, and the " +
			"sentence in this fixture is exactly the one a reader must not be left with.")
	}

	// AND THE CORRECTED FORM STILL PASSES, so the guard is asking for a
	// rewrite that can actually be written. Without this arm the test
	// above is satisfied by a guard that rejects every line in the repo.
	corrected := []string{
		"// unrelated",
		"// hit-testing used to walk document order, so the last child was hit first.",
		"// the overlay layer decides first now.",
	}
	if !qualifiedNear(corrected, 1) {
		t.Error("the corrected sentence is still reported. Deleting the hit-test " +
			"exemption must leave the epitaph and correction markers working, or every " +
			"comment about this walk becomes unwritable.")
	}
}

// THE THIRD PLANE: the Visibility contract's own wording.
//
// #465 made Hidden a user-visible INPUT change and #508 made "paints
// nothing" measurably false of the cell plane, and this PR states both in
// docs/architecture/input.md, docs/markup-reference.md and CLAUDE.md. Nothing
// checked the rest of the tree, and the rest of the tree was still
// teaching the old contract in four places — including layout.go's own
// const block, which is the declaration every other site quotes, and
// docs/learn/02-layout.md Step 5, which is the page a reader goes to in
// order to MAKE the choice. Neither is reached by the two planes above:
// deepestClaim and hitContractClaim scan for statements of the HIT
// contract, and these sites state the VISIBILITY contract, which no guard
// here modelled. That is the sweep's own headline finding restated — the
// issue's table was a grep for the phrasings already in the table.
//
// Raised in review of #458.
var retiredHiddenWording = []*regexp.Regexp{
	// THE CELL SPELLING IS THE SAME CLAIM, and it was outside these
	// patterns until review of #458 round 14 found layout.go's own
	// paintable saying "Hidden and Collapsed elements keep their state
	// but produce no cells" — the function hitTest reads, one file from
	// the const block this plane was written for. "Produce no cells" is
	// "does not paint" in other words, and #508 measured it false in
	// both directions.
	//
	// `owns no cells` is deliberately NOT in the alternation: that is
	// the Decorator contract (component.go, components/adorn.go, and a
	// dozen test comments), a different and true claim about a
	// component that paints nothing of its own, and none of those
	// sentences names Hidden. Only the verbs that assert what a HIDDEN
	// node does to the plane are here. (This rationale sat after the
	// literal's closing brace for one round, documenting neither it nor
	// the function below — the same drift this file is about.)
	//
	// Hidden, then the retired predicate, within one CLAUSE. The span
	// stops at a sentence boundary so "…Hidden. Collapsed paints
	// nothing" — which is TRUE of Collapsed, whose bounds are zero — is
	// not a hit, and at an EM DASH because this file's own prose uses one
	// to change subject: "Hidden is two claims — … — and a fixture that
	// paints nothing can only see the first" is about the FIXTURE, and
	// was the pattern's one false positive over the tree. Measured, not
	// guessed: the first draft reported it.
	regexp.MustCompile(`(?i)hidden[^.;:|—]{0,120}?(does ?n[o']t paint|paints? nothing|never paints|produces? no cells|paints? no cells|renders? no cells)`),
	regexp.MustCompile(`(?i)(does ?n[o']t paint|paints? nothing|never paints|produces? no cells|paints? no cells|renders? no cells)[^.;:|—]{0,60}?hidden`),
}

func statesTheRetiredHiddenWording(line string) bool {
	return matchesAny(line, retiredHiddenWording)
}

// hiddenPrefilterWords is one word, because the pattern already requires
// it: a file that never says "hidden" cannot state this rule, and any
// wider list would only cost the walk time. It goes through
// prefilterText like the others, so an emphasized `**Hidden**` still
// reaches the loop.
var hiddenPrefilterWords = []string{"hidden"}

var hiddenQualifierRes = historyEpitaphRes

var supersededOfHidden = regexp.MustCompile(`(?i)visibility|hidden|#508`)

func TestNoFileTeachesTheRetiredHiddenWording(t *testing.T) {
	scanForRetiredRule(t, visibilityRule)
}

var visibilityRule = rulePlane{
	states:    statesTheRetiredHiddenWording,
	prefilter: hiddenPrefilterWords,
	quals:     hiddenQualifierRes,
	of:        supersededOfHidden,
	plane:     planeVisibility,
	advice: "Hidden renders NO CONTENT and is NOT HIT-TESTED. \"Does not " +
		"paint\" is wrong in both halves: a hidden CONTAINER's " +
		"visible children still paint, and since #465 the hit walk skips a " +
		"hidden NODE, so a press lands on whatever is beneath it. " +
		"Say \"renders no content\" and say the node is not " +
		"hit-tested, the way layout.go, docs/architecture/composition.md and " +
		"docs/markup-reference.md do; or mark the sentence as " +
		"history with one of the markers in historyEpitaphRes.",
}

// TestTheRetiredHiddenGuardCanActuallyFire is the honesty arm the two
// planes above each carry: a negative assertion driven only by a clean
// tree cannot tell "nothing to find" from "switched off".
func TestTheRetiredHiddenGuardCanActuallyFire(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		want bool
	}{
		{"the wording layout.go carried", "Hidden // occupies space, does not paint", true},
		{"the tutorial's bullet", "- **Hidden** measures and arranges normally but paints nothing.", true},
		// THE NEXT TWO ARE ONE CASE, and splitting them is the point.
		// The first line is what dock.go carried on its own line, and
		// on its own it does not state the rule — the word "hidden" is
		// on the line ABOVE it. Read alone it looks like an exemption
		// the guard grants that sentence, which is the opposite of
		// true: in the tree the scan joins line i with i+1, and that
		// join is what caught dock.go (reverting the file reddens
		// TestNoFileTeachesTheRetiredHiddenWording). The second arm is
		// the joined pair, so the exemption cannot be read as intended
		// by somebody narrowing or deleting joinWrapped later.
		// Raised in review of #458.
		{"dock.go's second line alone, which is NOT how the scan reads it",
			`which the framework defines as "occupies space, does not paint".`, false},
		{"and the joined pair, which is",
			`the user's explicit rule, and it maps exactly onto gooey.Hidden, ` +
				`which the framework defines as "occupies space, does not paint".`, true},
		{"reversed", "paints nothing, which is what Hidden means", true},
		{"the current wording", "Hidden occupies space and renders no content", false},
		// THE CELL SPELLING, which is what paintable's own doc carried
		// (layout.go) — the function hitTest reads. It is the same
		// claim in other words, so the pattern covers it; the row below
		// is the one that keeps the Decorator contract out.
		{"paintable's wording", "Hidden and Collapsed elements keep their state " +
			"but produce no cells", true},
		{"a Decorator, for which owning no cells is true and has nothing to do with Hidden",
			"Decorator is implemented by components whose Render owns no cells of its own", false},
		{"Collapsed, for which it is true",
			"Hidden keeps its space. Collapsed paints nothing at all.", false},
	} {
		if got := statesTheRetiredHiddenWording(tc.line); got != tc.want {
			t.Errorf("%s: statesTheRetiredHiddenWording(%q) = %v, want %v",
				tc.name, tc.line, got, tc.want)
		}
	}

	// AND THE QUALIFIERS, which this arm exercised two of four of. Each
	// line states the retired wording AND carries exactly one
	// qualifier's phrase — the two-condition shape the table above
	// cannot express, because every row there is want:true or want:false
	// on `states` alone and never reaches qualifiedIn. See
	// eachQualifierClearsASampleAlone for why all four planes have this
	// now and only the cost plane had it before. Raised in review of
	// #458 round 13.
	eachQualifierClearsASampleAlone(t, "hiddenQualifierRes", statesTheRetiredHiddenWording, hiddenQualifierRes, []string{
		"Hidden occupies space, does not paint, which is no longer true.",
		"Hidden occupies space, does not paint is what this used to say.",
	})
}

// TestAReportNamesThePlaneItFound pins the plane name in the failure,
// which is the only part of that string not already asserted somewhere:
// the advice has been per-plane since #478, and the file:line is pinned
// by TestTheScanItselfReportsAFixtureFile. The first line was hardcoded
// to "z-order" for all three planes until this round, so a Visibility
// finding sent its reader to the wrong contract before they reached the
// advice that would have corrected them.
//
// IT READS THE GUARDS' OWN VALUES, and that is the difference between
// pinning the plumbing and pinning the wiring. The first version of this
// test spelled the pairing out a second time, and mis-wiring
// TestNoFileTeachesTheRetiredHiddenWording to planeZOrder was measured
// SILENT against it — the same defect scanFilesForResidue's own doc
// records one screen up. Raised in review of #458.
func TestAReportNamesThePlaneItFound(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	for _, tc := range []struct {
		name     string
		rule     rulePlane
		body     string
		notPlane string
	}{
		{"z-order", zOrderRule, "Some prose.\n\nDeclare the ToastHost LAST so " +
			"it paints on top.\n\nMore prose.\n", planeVisibility},
		{"Visibility", visibilityRule, "Some prose.\n\nHidden occupies space " +
			"and does not paint.\n\nMore prose.\n", planeZOrder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := retiredRuleProblems(write(tc.name+".md", tc.body), tc.rule)
			if err != nil {
				t.Fatalf("scanning the fixture: %v", err)
			}
			if len(got) != 1 {
				t.Fatalf("the scan reported %d problems, want 1 — this arm is "+
					"about what the report SAYS, so it has to have found "+
					"something: %v", len(got), got)
			}
			if !strings.Contains(got[0], "a retired "+tc.name+" rule") {
				t.Errorf("the report does not name the plane it scanned (%s):\n\t%s",
					tc.name, got[0])
			}
			if strings.Contains(got[0], "a retired "+tc.notPlane+" rule") {
				t.Errorf("the report names %s, which is not the rule this scan "+
					"looks for — that is the whole defect, a message sending the "+
					"reader to the wrong contract:\n\t%s", tc.notPlane, got[0])
			}
		})
	}
}

// guardedOtherwise is the rules that legitimately have no repo-wide
// scanForRetiredRule guard, and what reaches them instead. Anything not
// here must have exactly one.
var guardedOtherwise = map[string]string{
	"residueRule": "scanFilesForResidue, which TestNoFileTeachesTheRetiredInputRule " +
		"calls beside its own guard: the residue is the half-finished correction " +
		"a retired input claim leaves behind, so it is scanned with that rule " +
		"rather than on its own",
}

// TestEveryRulePlaneIsScannedExactlyOnce closes the call-site mutation
// that `rulePlane` did not, and it is strictly the worse of the two.
//
// Bundling the six values into one struct made
// `visibilityRule.plane = planeZOrder` fail, because guard and pin then
// read the same field. It left the ARGUMENT free: rewriting
//
//	func TestNoFileTeachesTheRetiredHiddenWording(t *testing.T) {
//		scanForRetiredRule(t, zOrderRule)   // was: visibilityRule
//	}
//
// scans the tree twice for z-order and never for Visibility, and `go
// test .` stays green — measured in review of #458. Nothing else can
// see it: TestAReportNamesThePlaneItFound constructs its rules itself
// and never asks which one a guard passes, and the guards themselves
// are negative assertions over a clean tree, which is precisely the
// shape scanFilesForRetiredRule's own doc warns about.
//
// SO THE PAIRING IS DERIVED FROM THIS FILE'S SOURCE, not spelled a
// second time — a second spelling is one more place to rewrite, which
// is the defect wearing a hat. The rule set comes from the
// `var X = rulePlane{…}` declarations, the call set from every
// `scanForRetiredRule(t, X)` and `scanFilesForRetiredRule(t, files, X)`,
// and the two must be a bijection. Point two guards at one rule and the
// duplicate AND the starved rule are both named.
//
// TWO CLAUSES, BECAUSE TWO THINGS CAN GO WRONG. The repo-wide guards
// are the `scanForRetiredRule(t, X)` call sites, and no two of them may
// name the same rule or the same plane — that is the mutation above,
// and either spelling of it (a duplicated ident, or a second rule
// declared with a plane already covered) is caught. Separately, every
// declared rule must be named by SOME scan call, which catches a rule
// declared and wired to nothing.
//
// THE SECOND CLAUSE IS AN EXPLICIT EXEMPTION, NOT A WEAKER TEST, and
// the round that made it weaker instead left the hole it was closing
// open one call shape over. It accepted a rule "named by SOME scan
// call", and scanFilesForRetiredRule is one — so rewriting
//
//	scanForRetiredRule(t, visibilityRule)
//
// to `scanFilesForRetiredRule(t, docFiles(t), visibilityRule)`, the
// variant that RETURNS findings instead of reporting them, left guards
// with two entries, both planes unique, visibilityRule still "named",
// and the Visibility plane scanned by nobody. Measured in review of
// #458, round seven — the same silent rewiring the test was written
// for, in the caller half rather than the argument half.
//
// So every declared rule must now be the argument of exactly one
// repo-wide guard, EXCEPT the ones guardedOtherwise names and says why.
// An exemption that has to be written down and justified does not grow
// by itself, which is the argument docFilesIn makes in this same file.
// A stale entry is a failure too: a rule that stops being declared, or
// starts having a repo-wide guard, leaves its exemption behind, and the
// exemption is exactly the thing that would then hide the next rewiring.
//
// PLANES ARE NOT UNIQUE ACROSS ALL RULES and this does not pretend they
// are: inputRule and residueRule deliberately share planeInput, the
// input walk's retired claim and the half-finished correction it leaves
// behind. The uniqueness is asserted over what the repo-wide guards
// scan, not over what the file declares.
func TestEveryRulePlaneIsScannedExactlyOnce(t *testing.T) {
	// EVERY TEST FILE IN THIS PACKAGE, not this one by name. The
	// hardcoded filename meant a rule and its guard moving to a sibling
	// _test.go together left the bijection unchecked without a word —
	// the same "exemption that grows by itself" shape this test's own
	// doc argues against, one level up. Raised in review of #458.
	names, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("listing this package's test files: %v", err)
	}
	if len(names) == 0 {
		t.Fatal("no *_test.go in this directory, so both sides of the " +
			"comparison below are empty and it proves nothing")
	}
	fset := token.NewFileSet()
	var parsed []*ast.File
	for _, name := range names {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		parsed = append(parsed, f)
	}
	inspect := func(fn func(ast.Node) bool) {
		for _, f := range parsed {
			ast.Inspect(f, fn)
		}
	}

	// name -> the identifier its `plane:` field names.
	declared := map[string]string{}
	inspect(func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 {
			return true
		}
		lit, ok := vs.Values[0].(*ast.CompositeLit)
		if !ok {
			return true
		}
		if id, ok := lit.Type.(*ast.Ident); !ok || id.Name != "rulePlane" {
			return true
		}
		plane := ""
		for _, el := range lit.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if k, ok := kv.Key.(*ast.Ident); !ok || k.Name != "plane" {
				continue
			}
			if v, ok := kv.Value.(*ast.Ident); ok {
				plane = v.Name
			}
		}
		if plane == "" {
			t.Errorf("%s declares no `plane:` naming a constant, so its report "+
				"cannot say which contract it scanned", vs.Names[0].Name)
		}
		declared[vs.Names[0].Name] = plane
		return true
	})
	if len(declared) == 0 {
		t.Fatal("no `var X = rulePlane{…}` declaration found in this package, so " +
			"both sides of the comparison below are empty and it proves nothing")
	}

	// TWO SETS. `guards` is the repo-wide entry point — where the
	// rewiring is silent — and `named` is what an exempt rule has to
	// clear instead: the rule appearing as the RULE ARGUMENT of
	// scanForRetiredRule or scanFilesForRetiredRule, at the positions
	// the `entry` table below gives.
	//
	// THAT IS NARROWER THAN "mentioned anywhere in the package's tests",
	// which is what this said. A rule reaching a scanner through a
	// further helper's own parameter — one step removed, the shape
	// scanFilesForResidue already has — is not named, and the
	// `exempt && !named[name]` arm would fire on it. The mechanism is
	// right and the sentence was the looser of the two, in the paragraph
	// a reader consults before adding an exemption. Raised in review of
	// #458.
	guards := map[string]int{}
	named := map[string]bool{}
	entry := map[string]int{"scanForRetiredRule": 1, "scanFilesForRetiredRule": 2}
	inspect(func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn, ok := call.Fun.(*ast.Ident)
		if !ok {
			return true
		}
		at, isEntry := entry[fn.Name]
		if !isEntry || at >= len(call.Args) {
			return true
		}
		id, ok := call.Args[at].(*ast.Ident)
		if !ok {
			return true
		}
		if _, isRule := declared[id.Name]; !isRule {
			// scanForRetiredRule's own forwarding call passes its
			// parameter `r`, which is not a declared rule.
			return true
		}
		named[id.Name] = true
		if fn.Name == "scanForRetiredRule" {
			guards[id.Name]++
		}
		return true
	})
	if len(guards) == 0 {
		t.Fatal("no scanForRetiredRule(t, <rule>) call found, so the clause " +
			"below has nothing to compare and this test proves nothing")
	}

	planes := map[string][]string{}
	for name, n := range guards {
		if n != 1 {
			t.Errorf("%s is the argument of %d repo-wide guards; one guard is "+
				"pointed at the wrong rule, so some other rule is scanned by "+
				"none", name, n)
		}
		plane := declared[name]
		planes[plane] = append(planes[plane], name)
	}
	for plane, names := range planes {
		if len(names) != 1 {
			t.Errorf("the repo-wide guards scan plane %s through %v — two of "+
				"them ask the same contract, so a third contract is asked by "+
				"nobody", plane, names)
		}
	}
	for name, plane := range declared {
		why, exempt := guardedOtherwise[name]
		switch {
		case !exempt && guards[name] == 0:
			t.Errorf("%s is declared and no repo-wide scanForRetiredRule names it, "+
				"so the plane it carries (%s) is scanned by nobody. Every guard in "+
				"this package is a negative assertion over a clean tree, so nothing "+
				"else goes red — including a guard rewired to the RETURNING variant, "+
				"scanFilesForRetiredRule, which reports nothing on its own. Point a "+
				"repo-wide guard at it, or add it to guardedOtherwise with the "+
				"reason", name, plane)
		case exempt && guards[name] != 0:
			t.Errorf("%s is exempted from the repo-wide bijection (%s) and has %d "+
				"repo-wide guard(s) anyway. Drop the guardedOtherwise entry: while "+
				"it stands, a later rewiring of that guard is exactly what it would "+
				"hide", name, why, guards[name])
		case exempt && !named[name]:
			t.Errorf("%s is exempted from the repo-wide bijection on the grounds of "+
				"%s, and no scan call names it at all — so the plane it carries (%s) "+
				"is checked by nothing and the exemption is what says so", name, why, plane)
		}
	}
	for name := range guardedOtherwise {
		if _, ok := declared[name]; !ok {
			t.Errorf("guardedOtherwise names %s, which is not a declared rulePlane "+
				"in this package. A stale exemption is the thing that would hide "+
				"the next rewiring", name)
		}
	}
}

// retiredCostClaim is the FOURTH plane, and it exists because the three
// above scan for the wrong thing to catch it.
//
// zOrderRule scans the z-order phrasings and visibilityRule the
// Visibility ones; inputRule scans what the hit walk ORDERS BY. None of
// them has a pattern for what the walk COSTS, which is a separate claim
// with its own retirement: #465 did not change which component a press
// lands on for an uncaptured move, it changed how often the walk runs at
// all. So "HitTest runs on every motion report" stayed true-looking and
// unreachable by every guard in this file, and it was corrected BY HAND
// in four separate rounds — mouse.go's godoc and docs/architecture/input.md in
// round 9, CLAUDE.md in the same round, and then component.go,
// overlayrank_test.go, components/hostalloc_test.go and
// overlayhit_test.go here. A claim corrected by hand four times is one
// nobody is guarding.
//
// THE CLAIM IS WRONG IN BOTH DIRECTIONS AT ONCE, which is why the
// qualifier is a word and not a citation. DispatchMouse walks when
//
//	m.captor == nil || (press && !m.held) || Kind == MouseRelease
//
// so a CAPTURED move reads the hit on NO motion event — a drag across
// the whole screen costs nothing — while the unheld press and the
// release that do read it are not motion events. "Every motion report"
// overstates the drag case and understates the other two.
//
// THE OPTIONAL `(\w+ )?` IS LOAD-BEARING. Without it the corrected
// sentences — "on every UNCAPTURED motion event" — would not match the
// pattern at all, and the plane would be exempting them by failing to
// see them rather than by recognising the qualifier. With it they match
// and are then cleared by costQualifierRes, which is the path the
// honesty arm below drives.
var retiredCostClaim = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(hit-?test(ing|s)?|the hit walk)\b.{0,60}?\bruns? on every (\w+ )?motion (report|event)`),
	regexp.MustCompile(`(?i)reads? it live\b.{0,60}?\bon every (\w+ )?motion (report|event)`),
	regexp.MustCompile(`(?i)allocation per cell of (\w+ )?pointer travel`),
	regexp.MustCompile(`(?i)paid on every (\w+ )?pointer move`),
}

func statesTheRetiredCostClaim(line string) bool {
	return matchesAny(line, retiredCostClaim)
}

// costPrefilterWords covers both shapes the patterns match: the motion
// phrasings and the allocation-per-travel ones, which can state the cost
// without the word "motion" anywhere on the line.
var costPrefilterWords = []string{"motion", "pointer"}

// costEpitaphRes is the NARROWED epitaph set the cost plane accepts,
// and costQualifierRes is what folds it in beside the scope words.
//
// IT DOES NOT USE epitaphRes, AND THAT IS MEASURED RATHER THAN
// FASTIDIOUS. qualifiedIn clears a hit if any qualifier matches a window
// of two lines either side, and epitaphRes' second pattern contains
// `no longer` — which is ordinary prose in exactly the paragraph this
// plane is aimed at. component.go's own sentence runs:
//
//	… hitTest reads it LIVE, through overlayOf, on every motion event.
//	So a non-constant rank NO LONGER merely restacks late …
//
// With epitaphRes folded in, that hit matched the pattern, was not
// cleared by any scope word, and was cleared anyway by the "no longer"
// two lines below it — so the plane exempted the very site it was
// written for and the guard reported nothing. Caught by mutating the
// corrected wording back and finding the scan still green.
//
// The two kept patterns are the ones that can only be a deliberate
// epitaph. `stopped being`, `was never`, `not any more` and the
// convention/position families go for the same reason `no longer` does:
// they are sentences people write about behaviour, not markers.
//
// IT IS NARROWER THAN historyEpitaphRes, WHICH IS NOW THE OTHER TWO
// PLANES' SET, and the difference is one pattern: the `no longer`
// family. It is a mask here, for the reason measured above, and a live
// marker on the input plane, where overlay-ranks.md:145 uses exactly
// "no longer true" to retire its hit-walk paragraph. So this stays a
// separate literal rather than becoming a slice of that one; what
// review of #458 round 16 carried to the siblings was the ARGUMENT,
// which cost them the two overlay-position patterns.
var costEpitaphRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)used to (say|state|be)|is what this said|is what this used to`),
	regexp.MustCompile(`(?i)superseded|retired`),
}

// costQualifierRes clears a cost sentence that scopes itself: the words
// that SCOPE the claim, plus costEpitaphRes. A citation is deliberately
// not among them — #465 is cited by sentences that state this cost
// wrongly, so accepting it would exempt exactly the lines this plane
// exists to find.
//
// There is no `(?i)uncaptured` entry either, and that is deliberate: `captured` is an
// unanchored substring match, so it matches UNCAPTURED too and the
// separate entry changed no outcome, including on the row written for
// it. A dead entry in a negative assertion is indistinguishable from a
// working one until the day it was supposed to fire — the same class
// the retiredRule loop already errors on, which the qualifier lists had
// no equivalent of, which is how it got in. The loop in
// TestTheRetiredCostGuardCanActuallyFire is that equivalent now. Raised
// in review of #458.
var costQualifierRes = append([]*regexp.Regexp{
	regexp.MustCompile(`(?i)captured`),
	regexp.MustCompile(`(?i)\bdrags?\b`),
}, costEpitaphRes...)

var supersededOfCost = regexp.MustCompile(`(?i)hit-?test|hit walk|motion|pointer|#465`)

func TestNoFileTeachesTheRetiredCostClaim(t *testing.T) {
	scanForRetiredRule(t, costRule)
}

var costRule = rulePlane{
	states:    statesTheRetiredCostClaim,
	prefilter: costPrefilterWords,
	quals:     costQualifierRes,
	of:        supersededOfCost,
	plane:     planeCost,
	advice: "The hit walk does not run on every motion report. Since " +
		"#465 DispatchMouse walks when the captor is nil, on an " +
		"unheld press, or on a release — so a CAPTURED move reads " +
		"the hit on no motion event at all and a drag costs " +
		"nothing, while the press and release that do read it are " +
		"not motion events. Scope the sentence: say UNCAPTURED " +
		"motion, or name the drag as the case that pays nothing. " +
		"The markers this test accepts are in costQualifierRes — " +
		"a #465 citation is NOT one of them, because the sentences " +
		"this plane exists to catch cite it too.",
}

// TestTheRetiredCostGuardCanActuallyFire is the honesty arm its three
// siblings each carry: a negative assertion driven only by a clean tree
// cannot tell "nothing to find" from "switched off".
//
// The `want: false` rows are the ones that matter here, because this
// plane's whole design is that the corrected sentences REACH the
// patterns and are cleared by a qualifier. A row that passes by not
// matching would hide a pattern that had stopped working.
func TestTheRetiredCostGuardCanActuallyFire(t *testing.T) {
	var samples []string
	for _, tc := range []struct {
		name string
		line string
		want bool
	}{
		{
			"the wording component.go carried",
			"hitTest reads it LIVE, through overlayOf, on every motion event (#465).",
			true,
		},
		{
			"the wording hostalloc_test.go carried",
			"the user pays one allocation per cell of pointer travel.",
			true,
		},
		{
			"the wording overlayhit_test.go carried",
			"HitTest runs on every motion report, and ?1003h sends one per cell crossed.",
			true,
		},
		{
			"the failure message's wording",
			"per-event garbage here is paid on every pointer move across the screen",
			true,
		},
		{
			"the scoped form reaches the pattern and is cleared by the qualifier",
			"HitTest runs on every UNCAPTURED motion report, and ?1003h sends one per cell crossed.",
			false,
		},
		{
			"naming the drag clears it too",
			"HitTest runs on every motion report except during a drag, which pays nothing.",
			false,
		},
		// THE TWO EPITAPH QUALIFIERS NEED A ROW EACH, because the loop
		// below asks every qualifier for a sample no other one clears —
		// and until these two rows existed, costEpitaphRes was carried
		// by the list it was appended to and nothing here could tell a
		// live entry from a dead one.
		{
			"an epitaph in the past tense clears it",
			"HitTest runs on every motion report, which is what this used to say.",
			false,
		},
		{
			"and so does naming the claim as superseded",
			"HitTest runs on every motion report — superseded by the capture skip.",
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := statesTheRetiredCostClaim(tc.line); !got && tc.want {
				t.Errorf("the cost plane does not match %q, so the four sites it "+
					"was written for would survive it", tc.line)
			}
			if !tc.want {
				// TWO CONDITIONS, and the second is the one that would
				// go quietly wrong: the line must MATCH the pattern and
				// then be cleared by a qualifier. A scoped sentence that
				// simply fails to match is exempted by the plane's
				// blindness rather than by its rule, and a later
				// narrowing of the pattern would look identical here.
				if !statesTheRetiredCostClaim(tc.line) {
					t.Errorf("%q does not reach the pattern at all, so it is "+
						"exempted by the plane not seeing it rather than by "+
						"costQualifierRes clearing it", tc.line)
				}
				if !matchesAny(tc.line, costQualifierRes) {
					t.Errorf("%q matches the pattern and no qualifier clears "+
						"it, so the guard would report a correctly scoped "+
						"sentence", tc.line)
				}
			}
		})
		samples = append(samples, tc.line)
	}

	// THE PREFILTER CONTRACT, checked rather than asserted in prose.
	//
	// costPrefilterWords gates every line before any cost pattern is
	// asked about it, and this plane stated the relationship in a
	// comment ("covers both shapes the patterns match") where its two
	// older siblings have it checked. The shared per-line gate's own
	// safety argument in retiredRuleProblems cites "the prefilter
	// contract in TestTheRetiredRuleGuardCanActuallyFire (and its
	// input-plane twin)" — a general claim resting on two of the four
	// planes that pass through it. A fifth cost pattern needing a word
	// outside {motion, pointer} — "runs per cell crossed", say — would
	// be skipped for essentially the whole tree with the negative
	// assertion still passing: a guard switched off by adding to it.
	// Raised in review of #458.
	for _, line := range samples {
		if !containsAny(prefilterText(line), costPrefilterWords) {
			t.Errorf("the cost prefilter would skip this LINE, and a file "+
				"containing nothing else from costPrefilterWords, so the "+
				"pattern that catches it can never run:\n\t%s\n"+
				"Either add a word to costPrefilterWords or keep the pattern "+
				"inside it.", line)
		}
	}

	eachQualifierClearsASampleAlone(t, "costQualifierRes", statesTheRetiredCostClaim, costQualifierRes, samples)
}

// eachQualifierClearsASampleAlone is EVERY QUALIFIER NEEDS A SAMPLE NO
// OTHER ONE CLEARS, and it is a helper rather than a loop because it
// landed on ONE PLANE OF FOUR and stayed there.
//
// `(?i)uncaptured` lived in costQualifierRes until review of #458 and
// changed no outcome, because `(?i)captured` is an unanchored substring
// match and matches UNCAPTURED as well — deleting it reddened nothing,
// including the row written for it. The loop written to close that was
// inlined in the cost arm, so `grep -n "clears no sample"` returned
// exactly one line while the three sibling planes had no equivalent:
// the z-order arm reached one of its nine entries, the visibility arm
// two of four, and the INPUT arm reached none at all — every one of its
// four `kept` sentences answers statesTheRetiredInputRule false, so the
// qualifiedIn call under that guard never ran. Measured in review of
// #458 round 13, which also deleted each qualifier against the tree and
// found fourteen entries across the four lists that changed no outcome
// when removed.
//
// That is the same shape as the defect it was written for, one plane
// over — a lesson learned in one place not protecting its sibling,
// which this file has now been on both sides of. This is the
// qualifier-side twin of the retiredRule loop that already errors on a
// pattern no sample reaches.
func eachQualifierClearsASampleAlone(t *testing.T, name string, states func(string) bool, list []*regexp.Regexp, samples []string) {
	t.Helper()
	// EVERY SAMPLE MUST STATE THE RETIRED RULE, and this check is
	// inside the helper rather than beside three of the four call
	// sites. A sample that does not state it is exempted by the plane's
	// BLINDNESS rather than by its qualifier, which is the cost arm's
	// own words for the defect — and the visibility plane had exactly
	// that: deleting the first half of one of its four samples left the
	// arm green. The z-order and input arms got the states half from
	// their own `kept` loops and the cost arm from its want:false rows;
	// putting it here is what makes this helper's "requires it of all
	// four" true of both halves. Raised in review of #458 round 14.
	for _, line := range samples {
		if !states(line) {
			t.Errorf("%s sample does not state the retired rule, so whatever "+
				"clears it is exempting a sentence the guard would never have "+
				"flagged:\n\t%s", name, line)
		}
	}
	for _, re := range list {
		alone := false
		for _, line := range samples {
			if !re.MatchString(line) {
				continue
			}
			others := 0
			for _, other := range list {
				if other != re && other.MatchString(line) {
					others++
				}
			}
			if others == 0 {
				alone = true
				break
			}
		}
		if !alone {
			t.Errorf("%s entry %v clears no sample that another entry does not "+
				"also clear: it is either dead or subsumed, and deleting it "+
				"would redden nothing. Add the sentence it exists to exempt.",
				name, re)
		}
	}
}
