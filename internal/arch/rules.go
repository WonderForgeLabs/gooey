package arch

// Rule is one of gooey's invariants: what holds, why, and what notices when
// it stops holding.
type Rule struct {
	Name string
	Says string // the rule as an instruction
	Why  string

	// Forbids is what the source may not have where Where says. Broken finds
	// each one, and Except names the places that may have it all the same.
	Forbids Kind
	Where   func(*Part) bool // nil is everywhere
	Except  []SiteException

	// Tests are the ones that fail when the rule is broken, each as its
	// folder and name: "prop.TestX", and "gooey.TestX" for the root.
	Tests []string

	// Gap is what none of them can see. A rule with no test at all has one.
	Gap string
}

// SiteException allows one function what its rule forbids, and says why.
type SiteException struct {
	File, Func string
	Why        string
	Issue      int // the issue that removes it, or 0 when it is meant to stay
	Times      int // how often the function has it, when that is not once
}

func outsideCore(p *Part) bool { return p.Layer != Core && p.Layer != Programs }

const sites = "internal/arch.TestTheSourceFollowsTheRules"

// Topics are the rules, grouped as the docs show them.
var Topics = []struct {
	Name  string
	Rules []Rule
}{
	{"Structure", []Rule{
		{
			Name:  "Imports follow the map",
			Says:  "Import only what the package's part may import, and only downwards.",
			Why:   "A layer that knows nothing of the ones above it can be read, tested and used alone.",
			Tests: []string{"internal/arch.TestImportsFollowTheMap"},
		},
		{
			Name: "Heavy dependencies live in nested modules",
			Says: "Put what needs an SDK or a protocol stack in a module of its own.",
			Why:  "An app that does not use it should not compile it.",
			Tests: []string{
				"internal/arch.TestImportsFollowTheMap",
				"gooey.TestNestedModulesRequireResolvableGooeyVersions",
			},
			Gap: "The map names each part's dependencies. Whether a new one is heavy is for the reviewer of that line.",
		},
		{
			Name:    "No reflection",
			Says:    "Resolve bindings to typed handles as the page loads, through registries and type switches.",
			Why:     "It keeps a later compiler from markup to Go possible (#59), and a wrong type is an error at load.",
			Forbids: Reflection,
			Tests:   []string{sites},
		},
		{
			Name:    "One place walks the children",
			Says:    "Leave walking the tree to the core. ChildComponents() is for the framework to call.",
			Why:     "Each walk needs its own bound against a tree that contains itself, and most of those outside the core have none.",
			Forbids: TreeWalk, Where: outsideCore,
			Except: []SiteException{
				{File: "components/adorn.go", Func: "findAdornmentLayer", Issue: 375, Why: "finds the page's adornment layer. No bound of its own"},
				{File: "components/adorn.go", Func: "inTree", Issue: 375, Why: "asks whether an adornment's target still exists. No bound of its own"},
				{File: "components/adorn.go", Func: "visiblyReachable", Issue: 375, Why: "asks whether it is on screen. No bound of its own"},
				{File: "components/buttonbar.go", Func: "contains", Issue: 375, Why: "finds which button has the focus. No bound of its own"},
				{File: "components/toast.go", Func: "hasFocusStop", Issue: 375, Why: "asks whether a toast's content takes the focus. No bound of its own"},
				{File: "control/markup.go", Func: "findParent", Issue: 375, Why: "finds the container to patch. No bound of its own"},
				{File: "control/markup.go", Func: "collectSubtree", Issue: 375, Why: "collects what a patch removes. It stops at a component that it has met"},
				{File: "control/markup.go", Func: "childSlot", Why: "counts one container's children. It walks nothing"},
				{File: "control/snapshot.go", Func: "Service.walk", Issue: 375, Times: 2, Why: "writes the tree for a client. Its bound is the depth that the caller asked for, if any"},
				{File: "hosts/player/view/view.go", Func: "mirror", Issue: 375, Why: "writes the tree for the page. It stops at gooey.MaxLayoutDepth"},
				{File: "hosts/player/view/desktop.go", Func: "drawer.covered", Issue: 375, Why: "walks beside the tree that mirror wrote, so it ends where that does"},
				{File: "serve/build.go", Func: "childrenOf", Issue: 375, Why: "the children for serve's tree of roles. No bound of its own"},
			},
			Tests: []string{sites, "gooey.TestEveryTreeWalkRefusesACycle"},
		},
	}},
	{"Properties and the UI goroutine", []Rule{
		{
			Name: "Only the UI goroutine touches a property",
			Says: "From another goroutine, post a function with Dispatcher.Post, and read or set there.",
			Why:  "Properties have no lock, by design.",
			Tests: []string{
				"gooey.TestDispatcherMarshalsSetsOntoTheLoopGoroutine",
				"gooey.TestEveryPostsRatherThanCalls",
			},
			Gap: "Nothing notices a Get or a Set on the wrong goroutine. CI runs some modules under the race detector, and that sees one only when a test makes it happen.",
		},
		{
			Name:  "The Get that runs is the subscription",
			Says:  "Read every property before an early return, and before && or ||.",
			Why:   "A Get that did not run this time leaves the dependencies, and the component goes deaf to it.",
			Tests: []string{"prop.TestConditionalDependenciesReRecord"},
			Gap:   "The test pins how prop works. A component that reads too late is found by a test that counts its repaints.",
		},
		{
			Name: "A stop closes and joins",
			Says: "A stop waits for the goroutine that it ends. List each goroutine in Jobs, with what ends it.",
			Why:  "After Close nothing posts any more. A stop that only signals makes that true most of the time.",
			Tests: []string{
				sites,
				"gooey.TestEveryStopIsABarrierNotASignal", "gooey.TestDelaysStopIsABarrierNotASignal",
			},
			Gap: "The list says whether a goroutine is joined, and a reviewer reads it. gooey/leak fails a package's tests when one is left running. No test runs the signal handling of Windows.",
		},
	}},
	{"Layout and paint", []Rule{
		{
			Name:    "A parent lays out through MeasureChild and ArrangeChild",
			Says:    "Do not call a child's Measure or Arrange. Base.Arrange on yourself is fine.",
			Why:     "Those two apply margin, size, alignment and visibility. A direct call drops all four without a word.",
			Forbids: ChildLayout,
			Except: []SiteException{
				{File: "layout.go", Func: "MeasureChild", Times: 2, Why: "this is the call"},
				{File: "layout.go", Func: "ArrangeChild", Times: 3, Why: "this is the call"},
				{File: "layout.go", Func: "layoutTree", Times: 2, Why: "the root has no parent, and rootSlot applied its layout"},
				{File: "apps/wysiwyg/drag.go", Func: "editor.cellsThrough", Times: 2, Why: "asks a Grid where its cells are, then puts back what it had"},
			},
			Tests: []string{sites},
		},
		{
			Name: "A component paints only its own cells",
			Says: "Draw inside your bounds, and leave your children to paint themselves.",
			Why:  "Each Render is its own paint node, so a change repaints the components that read it and no more.",
			Tests: []string{
				"render.TestEveryWriterHonoursTheClipNotJustTheBuffer",
				"components.TestComposerDamageIsPerComponent",
			},
		},
		{
			Name:  "The two ways to paint agree",
			Says:  "Change Composer and gooey.Compose together.",
			Why:   "Most component tests draw with Compose, and the screen is drawn by the Composer.",
			Tests: []string{"gooey.TestBothPaintPathsAgree", "gooey.TestBothPaintPathsAgreeOnRanks", "gooey.TestBothPaintPathsAgreeOnLeafOcclusion"},
		},
		{
			Name:  "Paint and the click use one order",
			Says:  "Raise something with Overlay and OverlayRank, never with a second list.",
			Why:   "What is on top has to be what the mouse hits.",
			Tests: []string{"gooey.TestARankOrdersHitTestingAsWellAsPaint"},
		},
		{
			Name: "Widths are columns",
			Says: "Measure with render.StringWidth, cut with render.ClipCols, write with Buffer.SetString.",
			Why:  "A wide character is one rune and two cells.",
			Tests: []string{
				"components.TestMeasureCountsColumnsNotRunes",
				"gooey.TestNoLoopBuildsTextFromCellRunes",
			},
			Gap: "A component that counts runes is found only by a test that gives it wide text.",
		},
	}},
	{"Input", []Rule{
		{
			Name:    "An event is a gooey.Action",
			Says:    "Give an event field the type gooey.Action, and ask gooey.CanExecute before you offer it.",
			Why:     "An Action can say that it is disabled, and markup can bind one. A func() can do neither.",
			Forbids: FuncEvent, Where: func(p *Part) bool { return p.Layer == Core || p.Layer == Components },
			Tests: []string{sites},
		},
		{
			Name:  "One stream of input",
			Says:  "Keys, mouse and paste arrive on the one channel of Screen.Events, in the order of the wire.",
			Why:   "Two channels could swap a click and the key before it.",
			Tests: []string{"term.TestEventsIsSingular", "input.TestDecodeMixedStream", "input.TestPasteKeepsTheKeysAroundItInOrder"},
		},
		{
			Name:    "Nothing calls Fd()",
			Says:    "Reach the terminal's descriptor through SyscallConn().Control, as Screen.control does.",
			Why:     "Fd() makes the file blocking, and then nothing can end a read that waits.",
			Forbids: FdCall,
			Tests:   []string{sites, "term.TestFdDetachesTheFileFromThePoller", "term.TestRestoreJoinsDecoderOnTTYAfterIoctls"},
		},
		{
			Name:  "Nothing reads a terminal that was given back",
			Says:  "Give the terminal back with Screen.Restore, which waits for the decoder.",
			Why:   "A reader that stays behind eats the keys of the shell, or of the program that has the terminal now.",
			Tests: []string{"term.TestRestoreJoinsDecoder", "term.TestRestoreJoinsDecoderWithUnreadEvents"},
		},
	}},
	{"Markup", []Rule{
		{
			Name: "A page fails as it loads",
			Says: "Check names, types, arguments and namespaces in the build, not on the click.",
			Why:  "A page that loads has no surprise left in a button that nobody pressed yet.",
			Tests: []string{
				"markup.TestUnknownAttributeIsALoadError", "markup.TestAnUnknownTextBindingIsALoadError",
				"markup.TestEveryGooeyFileInTheRepoHasValidAttributes",
			},
		},
		{
			Name: "Markup gets what the host registered",
			Says: "Behavior that reaches outside comes from a namespace, and registering it is the grant.",
			Why:  "A page may be written by someone else.",
			Tests: []string{
				"markup.TestASealedContextIgnoresTheGlobalRegistries",
				"serve.TestOpenRefusesUngrantedNamespaces", "grpc.TestGrantRefusesValuesOutsideTheGrant",
			},
		},
		{
			Name:  "The control plane has one set of calls",
			Says:  "Add a call to control.Service. grpc and mcp only carry it.",
			Why:   "Two implementations would differ in what a grant lets through.",
			Tests: []string{"control.TestTheArchitectureDocListsEveryRemoteMethod", "mcp.TestTheGRPCContractTableNamesEveryTool"},
		},
	}},
	{"Memory", []Rule{
		{
			Name:  "A list that shrinks lets go",
			Says:  "Clear a reused slice to its capacity when its elements hold references. x = x[:0] does not.",
			Why:   "What is left past the end keeps components and closures alive as long as their owner.",
			Tests: []string{"gooey.TestEveryReusedSliceThatHoldsAReferenceClearsToCap"},
		},
	}},
}

// Rules are the rules of every topic.
func Rules() []Rule {
	var all []Rule
	for _, t := range Topics {
		all = append(all, t.Rules...)
	}
	return all
}
