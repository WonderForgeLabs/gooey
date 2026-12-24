# Pseudo-elements in the vocabulary

**Issue:** [#429](https://github.com/WonderForgeLabs/gooey/issues/429) — "in
wysiwyg app, when i have a menu bar on the design, why don't i see the child
properties to set content for menu item?"

## What was actually wrong

The report reads as one missing panel. It is three defects that produce the
same screen, and fixing any one of them alone leaves it unchanged.

1. **`<Menu>` and `<MenuItem>` were not declared.** They existed only as two
   strings inside `defMenuBar.Children.Only`, so nothing in the vocabulary
   knew a `<MenuItem>` has a `Text`. `AttrsFor` returned an empty set. There
   was nothing for a property grid to show.
2. **Nothing could select one.** Selection runs through `FocusManager.HitTest`,
   which answers with a *component*; `buildMenuBar` consumes its children as
   data and the bar draws the items itself, so no component under the cursor
   belongs to a `<Menu>` or a `<MenuItem>`. The double-click drill cannot reach
   what the pointer cannot hit.
3. **The property grid resolved the selection in the palette.**
   `editor.target()` scanned `ed.palette`, which is the catalog minus what may
   not be *placed*. That is a different question from what may be *set*, and
   the two came apart the moment a nested element became selectable — so the
   fix for (1) would have been invisible even after (2).

Note that (3) is a defect the first two *created*. Declaring the elements and
then excluding them from the palette reproduces the reported symptom through
the machinery built to remove it.

## `ElementDef.ParsedBy`

The vocabulary had no way to say **"declared here, read there"**. The only
shape available was `<Tab>`'s: a nil `Proto`, `Known: false`, and an `Opaque`
reason. That is honest for `<Tab>`, whose attributes really are whatever
`<Tabs>` cares to read and whose content is an arbitrary subtree. It is wrong
for `<MenuItem>`, whose surface is exactly the five attributes `buildMenuBar`
reads and rejects anything else about.

`ParsedBy` names the element whose `Build` consumes this one's attributes.
Both `<Menu>` and `<MenuItem>` are `ParsedBy: "MenuBar"` — the element that
*parses*, not the parent, because `buildMenuBar` walks both levels.

**It is checked, not trusted**, and that is what makes it a field rather than
a comment. `markup/internal/catalogen` resolves an element's `Build` through
this name, so a wrong one — or a right one that stops reading an attribute —
fails `TestDeclaredVocabularyMatchesTheCode` exactly as an ordinary element's
own drift does.

Two things had to change in the checker for that to work:

- `scanChildAttrs` walks the host's `Build` and **splits** its attribute reads
  in two: the ones taken off the host's own element, and the ones taken off
  some other element variable. For a `ParsedBy` host those other variables
  *are* its pseudo-children — `c` and `ic` in `buildMenuBar` — so the second
  set is the pseudo-elements' surface. `attrOf` insists the receiver be `e`
  and stays that way: it is what stops an ordinary element claiming a
  neighbour's reads.
- The driver is two passes. A `ParsedBy` element needs another element's
  `Build`, which may be declared in a file the walk has not reached.

**The split is the whole point, and collapsing it is a silent hole.** A first
draft counted every read in the body, so a pseudo-element could declare an
attribute only the **host** reads off *itself* and pass: `<MenuItem>`
declaring `Style` — which `buildMenuBar` reads off the bar — was green, while
`<MenuItem Style="…">` loaded clean and was dropped on the floor. The host's
own element is identified by the parameter declared `Element` in the body
being walked rather than assumed to be `e`, because a hardcode would
mis-split the first host that names its parameter anything else.

`scanChildAttrs` also applies `scan`'s `generic` deny-list and
`passesElement`. Without them it follows `build` / `buildChildren` /
`checkAttrs` into the general builder machinery and collects literals
belonging to no element — and because `checkPseudoPool` used to compute its
two sets with *different* walks and subtract them, those literals were
reported as attributes nobody wrote. One walk, two outputs, comparable by
construction.

Three more followed from the same question — *which element does this read
belong to* — and each was a way of answering it wrongly:

- **The `universal` skip does not apply to a pseudo-element.** Skipping
  `Margin`/`Width`/`Visibility` is right for an ordinary element, whose
  `applyLayout` consumes them outside its `Build`. A pseudo-element has no
  `applyLayout` — `Pseudo` makes `TakesLayout` false, so `vocabulary()`
  never adds the universal set — but `checkAttrs` allows anything in
  `spec.Attrs`. (This said "a nil `Proto` makes `TakesLayout` false", which
  stopped being true in review of [#486](https://github.com/WonderForgeLabs/gooey/pull/486):
  a nil `Proto` now answers `true` where the def carries a `Build`, and
  `Pseudo` is the conjunct that answers for the menu elements. The same
  sentence was corrected in `markup/internal/catalogen/catalogen.go` and
  `markup/markup.go` by that branch; this was its third copy.) So *declaring* `Margin` on `<MenuItem>` made it settable,
  unread and silently dropped, with the whole suite green and
  `<MenuItem Text="Open" Margin="3"/>` building with `err == nil`. The
  silent-drop defect again, one set of names over.

  That document no longer reproduces it, and the reason is a different
  fix: [#461](https://github.com/WonderForgeLabs/gooey/issues/461) made a
  universal attribute on a pseudo-element a load error outright, so
  `<MenuItem Margin="3"/>` is now refused with *"`<Menu>` reads
  `<MenuItem>` as data, so it builds no component for Margin to apply
  to"* whether or not the declaration exists. The reproduction above is
  historical; the check this section describes is still the one that
  stops the DECLARATION.

  **And "universal" was not the whole set.** Review of #486 measured the
  same gate one spelling over: `<Tab Name="Zonk">` was refused while
  `<Tab Grid.Row="1">` loaded, was dropped and reported nothing. An
  attached property is an instruction to the element's *container* about
  a component, and a pseudo-element has none to instruct — so it is
  refusable by the argument this section already makes, without knowing
  the element's own surface. That last clause is what makes it sayable
  of a `<Tab>`, whose `Opaque` annotation means the ordinary
  unknown-attribute gate cannot fire; for `<Menu>` and `<MenuItem>` that
  gate already covered both cases, which is why the fix is the attached
  rule alone rather than a widening to `spec.Attrs`.
- **The helper idiom is a read.** `scan` recognises `Bound(e, ctx, "Text")`
  and `optDuration(e, "Tick")`; the child walk saw only `x.Attrs["…"]`. That
  gap is loud in the wrong direction — the declaration is real and the read is
  invisible, so it produces a **false over-declaration**, a red test asserting
  the opposite of what the code does.
- **A pseudo-element's own `Build` is scanned too.** `Check`'s `ParsedBy`
  branch `continue`s before the ordinary two-direction scan, so a `ParsedBy`
  def whose `Build` reads anything had that read unattributed *and* the
  declaration serving it reported over-declared. Legal shape; today's two only
  return "only valid inside…" errors.

`markup/internal/catalogen` had **no tests at all**, which is how all five
holes got there: none is reachable from the real vocabulary, so none could be
pinned against it. `testdata/src` and `testdata/hostread` are fixture packages
(parsed with `go/ast`, never type-checked). They are near-twins, not one line
apart: `diff -u` shows the `package` clause, a `{Name: "Style"}` declaration
read off the HOST, and a `_ = c.Attrs["Margin"]` universal read off a pseudo
child. Each exists to exercise a case the other does not.

That they must stay in step is the thing to watch, because **neither is
compiled** — `testdata/` is skipped by `go build` and `go vet`, so nothing
reports a fixture rotting. They have already diverged in the dimension
`go/ast` cannot see: `hostread` dropped two of `src`'s explanatory comment
blocks while keeping the code they explain. Restored, and worth restoring
again if it recurs — the comments are the only record of which case each
line is for.

**The check splits by what is decidable, and only one thing is actually lost.**
One `Build` parses several pseudo-elements — `buildMenuBar` reads both
`<Menu>`'s `Title` and `<MenuItem>`'s `Text` — and the attribute names in it
carry no record of which element they came off. So:

- **Over-declared** is decidable per element (`checkPseudo`): an attribute the
  declaration claims and the host never reads.
- **Under-declared** is decidable per *family* (`checkPseudoPool`): an
  attribute the host reads off a child that **no** element naming that host
  declares. The finding is addressed to the host, because that is the honest
  address — the fix is to add it to whichever child it belongs on, and this
  cannot say which.
- **Declared on the wrong sibling** is what is genuinely lost, and it is lost
  in **both** directions: the attribute is in the host's union, so
  `checkPseudo` sees nothing, and the union is covered, so `checkPseudoPool`
  sees nothing either. Measured — a `Text` `AttrSpec` on `defMenu` leaves
  `markup`, `catalogen` and `apps/wysiwyg` green while
  `<Menu Text="ghost">` loads clean and is dropped.

  This bullet used to say the case was "at least visible in the property grid",
  citing `TestASelectedMenuOffersItsTitle`. That test is a **presence** loop
  that returns on the first match: it catches an attribute *moving* off
  `<Menu>` and cannot see one being *added*. Presence is not partition, and a
  mitigation that does not mitigate spends the attention that would have caught
  the bug — which is the same shape as the false claim this record corrects two
  sections down.

  The partition is pinned by `markup.TestTheMenuFamilyKeepsItsExactSet`, whose
  sets are **literal**: derived from `defMenu`/`defMenuItem` they would assert
  the declarations against themselves and pass on any gain.

### The claim that was false, and what it cost

An earlier draft of this record and of the code gave up the under-declared
direction outright, on the grounds that *"under-declaring stays loud the
ordinary way, because unknown attributes are rejected at load."*

**That was false for exactly the elements `ParsedBy` covers.** `checkAttrs`
runs inside `build()`, and a pseudo-element never reaches `build()` — that is
what "consumed as data" means. `<Gooey><MenuBar><Menu Bogus="x"><MenuItem
Text="Open" Frobnicate="yes"/></Menu></MenuBar></Gooey>` loaded clean. So
`<Menu>` and `<MenuItem>` were, briefly, the only elements in the vocabulary
with **neither** direction of the drift check guarded — the silent-drop defect
reachable through the one corner of the vocabulary the loader never looked at.

Both halves of the repair shipped, and they are deliberately redundant:

- `buildMenuBar` calls `checkAttrs` on its `<Menu>` and `<MenuItem>` children
  (before the `Separator` short-circuit, so a typo on a separator is reported
  rather than skipped past). This makes the sentence true.
- `checkPseudoPool` exists anyway, because a guard resting on a claim about
  somebody else's code is one refactor from being wrong again.

`TestAnUnknownMenuAttributeIsALoadError` pins the first;
`TestTheMenuVocabularyStillLoadsWhatItDeclares` is its other half, so a check
that rejected everything could not pass.

## `ElementSpec.Nested` — derived, not declared

The designer's palette filtered with `e.NonVisual || e.Name == "Tab"`. That
check was correct and unmaintainable in the same breath: the second nested
element would have been offered silently, producing markup the loader refuses,
with nothing anywhere going red.

The answer already exists in the vocabulary, and `markNested` derives it over
the assembled catalog rather than over the registry — so a host's own
restricted container contributes on the same terms as a builtin. A hand-set
flag would have been a second copy of a fact the registry already carries,
which is the drift `ElementDef`'s own doc comment gives as the reason the
behavioural axes are derived.

**It takes two conjuncts, and the first draft had only the second.** Reading
`Children.Only` alone is the *converse* of the property wanted, and the two
are not equivalent: `ModeRestricted` says "this container accepts only these",
`Nested` says "this element is accepted only inside a container that names
it". A host declaring a toolbar with `Only: []string{"Button"}` — an entirely
reasonable container — would mark `<Button>` nested and vanish it from every
palette, silently. Restricting a container says nothing about where its child
may otherwise go.

`Pseudo` closes it: an element that builds no component cannot stand anywhere,
because there is nothing for it to be. So `Nested = Pseudo && named-in-an-Only-list`.

Nothing shipped can fail that, because every restricted container in the box
names pseudo-children — so
`TestARestrictedContainerDoesNotHideARealElement` constructs the case with a
host-declared `<HostBar>` restricted to `<Button>`. A guard that cannot fail
is not a guard.

**Assigned, not or-ed.** `markNested` runs twice over overlapping data —
`BuiltinElements` marks, then `Catalog` re-runs over a list seeded from it —
so a conditional set would *accumulate* rather than derive. `TestMarkNestedIsIdempotent`
pins it directly, because the shipped catalog cannot tell the two apart.

`<Menu>` is both: a restricted container *and* a nested element. That is
exactly why "may this be placed on its own?" had to become a question about
the element rather than about its role.

## `ElementSpec.Pseudo` — and the mis-pairing it found

Looking for the selection route turned up a live bug in `mapNodes`, in the
function whose doc comment says it exists to prevent it.

`pairsAgree` checks a positional correspondence between document children and
built components using `Context.Named`, and it acknowledged a gap: "a node
with no Name and no named descendants cannot be checked either way, and then
the count is all there is." A `<MenuBar>` holding **one** `<Menu>` hands back
exactly one child — its dropdown surface — so the counts agreed and the
`<Menu>` node was mapped onto the popup. Two menus and the counts disagree and
the descent stops correctly; one menu and it does not. A correctness guard
that depends on how many children the user happened to write is not one.

`Pseudo` is the declared form of "builds no component of its own", derived
from a nil `Proto` **and a stated reason** — `Opaque`, or a `ParsedBy` naming
the reader. An element carrying it can never be paired with anything.

The second conjunct is not belt-and-braces.
`TestDeclaredElementsCarryAProtoOrSayWhyNot` forces a `Proto`-less element to
say why, but it ranges over `definedElements()` — the *builtin* registry — and
never sees anything a host puts in `Context.Elements`. A host def with a real
`Build` and no `Proto` is legal and nothing rejects it, so deriving from the
nil alone would make it silently pseudo: dropped from any palette filtering
`Nested`, and unselectable-through in the designer, with no error anywhere.
Nothing in this repo trips it, which is why
`TestAHostElementWithNoProtoIsNotPseudo` constructs the case.

## The gesture: `alt+enter`, on the root

`esc` selects the parent (WPF's spelling). Its inverse selects the first child,
and for a pseudo-element it is the **only** route in.

Two shapes were tried and rejected against the running page, and both would
have passed against a direct call to `ed.selectChild`:

- **Bare `enter` on the root** never fires. The bubble offers a node's own
  handlers before its ancestors' `KeyBinding`s, and `enter` is the toolbox's
  `Activate`, the inspector's row editor and every caret editor's commit —
  there is no focus position in the app where a root `enter` would arrive.
- **`enter` scoped to the design pane** never fires either. `*preview.Pane` is
  not in the focus order at all: it is a `gooey.Frozen` host, which is why
  presses are *retargeted* to it rather than routed through it. Nothing
  focused passes through that subtree.

`alt+enter` on the root is global like `esc`. The `alt` prefix is safe here
where `alt+<letter>` would not be — a root binding is offered the key before
the menu mnemonics are, and `enter` is not a letter any menu title can carry.

**One degradation is worth naming**, because this is the pair where it is not
harmless. `alt+X` is ESC followed by X in one read; split across two reads,
`decodeEsc` resolves the lone ESC to `KeyEsc` once idle, so `alt+enter`
becomes `esc` plus an unbound `enter` — which fires `SelectParent`, one level
the **opposite** way. Every `alt+*` binding in the app shares the mechanism
and this is not new, but the others degrade into a no-op and this one degrades
into the inverse action. In practice the two bytes arrive together.

**First child, not the last selection remembered per node.** Restoring where
you were is nicer to use and needs state that every edit, retype, delete and
undo must then invalidate — the same argument `selectionScope` makes, decided
the same way. `esc` climbs back out, so the round trip costs one keypress
either way.

## The cost that no correctness test can see

`pairAgrees` answers "is this element pseudo?" once per document node, and the
obvious way to answer it — `ed.specOf` — ranges over `Context.Catalog()`.
`Catalog()` is **not a getter**: it re-derives every builtin spec with fresh
`Attrs` copies, re-runs `markNested`, and sorts — ~87 allocations per call,
and a glob-and-parse of every include file when a context has them. `mapNodes`
runs from `rebuild()`, which fires on every drag frame, every `alt+k` and
every property edit.

Measured on a 120-node document: **17,585 allocations per rebuild** with the
per-node lookup, **6,630** with it hoisted. Every correctness test passes
either way.

So the set is derived once, in `loadPalette`, beside the palette — they
answer different questions about one catalog read, and must not come from
different reads of it. `TestARebuildDoesNotRebuildTheCatalogPerNode` bounds
the allocations, because nothing else would notice.

**And there is a second path, which that ceiling is blind to.** `target()`
resolving the selection in the catalog — the fix for defect (3) above — put a
`Catalog()` call on `attrRows()`. That is O(1) per call, so a rebuild-ceiling
test cannot see it; but `attrRows` is evaluated by `ed.attrItems`, a
`prop.NewComputed` bound to `<ItemsView Items="{{.AttrItems}}">`, so it runs
**inside that ItemsView's paint node** on every repaint after an `ed.rev`
bump, and again per keypress from `selectedRow()` and per commit from
`valueEditor.Write`. With `Includes` set it would be `fs.Glob` plus a
`Declarations` parse of every file, inside a `Render`, which has nowhere to
put an error.

Measured: `attrRows()` costs **91** allocations reading the map and **180**
rebuilding the catalog. `ed.specs` is that catalog by name, taken in
`loadPalette` from the same read as the palette and the pseudo set, and
`specOf` reads it too — it was paying the rebuild three times inside one add
gesture. `TestAttrRowsDoesNotRebuildTheCatalog` bounds it at 135, from both
measurements rather than a guess.

## Both pseudo-element rules were phrased over the builtins only

The three builtin pseudo-elements share a shape that is not the general
one: every one of them sits under a `ModeRestricted` container, and the
only content any of them restricts itself to is another pseudo-element.
Two rules were written against that shape and neither holds off it. A
host's own registration is where they come apart, and no builtin fixture
can show it — which is why both tests below construct one.

**Placement is not `namesChild` alone.** The stand-down that lets a
misplaced element's `Build` report the larger fault asked
`acceptedByParent` — since replaced by `misplaced`, which is where the
reasoning below now lives — and that predicate asked whether the parent
is a `ModeRestricted` container naming this element. `ModeRestricted` is the operative word: a
host container that hands its children to `BuildChildren` takes *many* of
them and enumerates nothing, so every correctly-placed pseudo-child under
it read as misplaced and lost the exhaustive unknown-attribute gate along
with the universal refusal. Measured on a host `<Table>` (`ModeMany`)
holding a `<Row>` (`ParsedBy: "Table"`, `Known: true`, `Attrs: [Label]`):

```
<Table><Row Label="a" Bogus="x"/></Table>   ->  <nil>
<Table><Row Label="a" Name="n"/></Table>    ->  <nil>
```

`origin/main` refused both. So the branch that exists to make a
pseudo-element's attributes visible had made a host's invisible — #461,
one registration tier over.

`readerOf` **was** the repair, and it took two routes, because the parent's
`Children.Only` cannot answer for a parent that has none. Where the
parent restricts its children that list *is* the placement rule and a
miss is a genuine misplacement; where it restricts nothing, `ParsedBy` is
the declaration left, and it is the same fact from the element's own
side. Scoping it that way is what keeps `<MenuBar><MenuItem Name="x"/>`
deferring to `defMenuItem.Build` even though `MenuItem.ParsedBy` is
`<MenuBar>`. The live rule is `misplaced` + `declaredHome`
(`markup/attrcheck.go`), with three answers rather than two — see the
paragraph below that records the replacement.

**The content remedy is decided per attribute, not per element.**
`pseudoRemedy` asked whether the content inside was a pseudo-element,
which reads as "does the content build something a universal can land
on". It does not follow. `<Timer>`, `<KeyBinding>`, `<Tooltip>`,
`<Validate>`, `<TypeAhead>`, `<ValidationMarker>` and `<Companion>` all
build a component and all take `Name`, and not one of them carries a
`Layout` — so a pseudo-element restricted to any of them was told to move
a `Margin` onto content that refuses it for the same reason:

```
<Deck><Panel Margin="2"/></Deck>
  -> ... no component for Margin to apply to; put it on the content inside instead
<VStack><Timer Margin="2" Interval="1s"/></VStack>
  -> no such attribute; this element takes Enabled, Interval, Name, Tick
```

`acceptsInside` asks `ctx.vocabulary` — the function that will judge the
prescribed document — with the pseudo-element as the destination's
parent. `Name` on the same `<Panel>` still gets the remedy, so the answer
genuinely differs by attribute and the test asserts both directions.

**The test's own predicate had the same bug.**
`TestARefusalPrescribesOnlyAPlaceThatExists` checks the production answer
against `acceptsAUniversal`, which mirrored the element-level predicate
character for character and was asked once per element for all eight
names. It agreed with the bug by construction. It is now asked per
attribute and restates the rule over `ElementSpec` rather than calling
`ctx.vocabulary`, because a helper that calls the implementation cannot
disagree with it.

**And the repair above was itself phrased over one of three
spellings.** `Pseudo` is `Proto == nil && (Opaque != "" || ParsedBy !=
"")`, so it is true two ways, and `readerOf`'s second route asked only
about `ParsedBy`. An `Opaque`-declared host pseudo-element under a
`ModeMany` container matched neither route, stood down, and lost the
same gate — #461's silent-drop class with one field substituted for the
other. `misplaced` replaces it with a rule that has three answers rather
than two: the parent names this element, the catalog names a *different*
home, or the catalog names **no** home at all. Only the middle one is a
misplacement, and only a misplacement has a placement diagnosis worth
deferring to; "the catalog knows no home" is not a destination.

**`Pseudo` is not "builds no component", and two refusals rested on
that.** The derivation says nothing about `Build`. A host
`Context.Elements` def may carry `ParsedBy` *and* a real `Build`, and
then `buildComponent` calls `named()` on what it returns and `attachAll`
on its attachments — so refusing `Name` and every `<X.Foo>` on it broke
a page that loaded, with a reason that was false. The discriminating
question is the CALL SITE: an element reaching `checkAttrs` from
`buildTabs` or `buildMenuBar` was walked out of `e.Children` and is
consumed as data; one reaching it from `build()` is about to be built,
whatever the catalog says about who declared it. `checkAttrs` takes that
as a parameter now, and it is also what decides whether `Name` is in the
element's vocabulary.

The suite had encoded the false claim: the previous round's fixtures both
gave their pseudo def a real `Build` and then required `Name` on it to be
a load error. The fixture now carries all three spellings — `ParsedBy`
with a `Build`, `Opaque`, and `ParsedBy` with none — and derives its
assertions from them.

**The remedy's default arm never asked the content, and it is `<Tab>`'s
live path.** `pseudoRemedy` consulted `acceptsInside` on the
`ModeRestricted` arm and answered unconditionally everywhere else.
`<Tab>` is `ModeUnknown`, so the one pseudo-element whose content is
actually present in the document was the one whose content was never
consulted: `<Tabs><Tab Header="a" Margin="2"><Timer Interval="1s"/></Tab></Tabs>`
was told to put the `Margin` on a `<Timer>` that refuses it. For
`ModeUnknown`/`ModeMany`/`ModeOne` the content is a fact of the
document, so the function takes the `Element` and asks `e.Children`.

**A registered element with no `Build` was a SEGV.** Reproducing the
first of these turned it up: `buildComponent` called `d.Build` without
asking whether there was one, and a pseudo-element's natural host
declaration has none — `ParsedBy` means "declared here, read there", so
there is nothing to put in the field. It is the stand-down's own
precondition: that gate defers to "the element's own `Build`, which is
about to say something more useful", and for this shape the something
more useful was a nil dereference inside a load. `noBuild` answers with
the sentence the gate promises, phrased from the catalog — the reader,
and the placement that follows from it.

**The stand-down became a hold.** The gate first returned nothing for a
misplaced element and trusted its `Build` to report the placement. Nothing
obliges a host's `Build` to do that, so `<VStack><Built Label="a"
Bogus="x"/></VStack>` loaded clean and dropped `Bogus` — #461 again, through
the gate that was added to close it. `checkAttrs` now computes the attribute
fault and wraps it in `deferredFault`. `build` reports the error of
`buildComponent` if there is one, and the held fault if there is none. So
where this page says that the check stands down, it now holds its fault.

## What is checked

Every clause below was verified by reverting it alone and watching the named
test go red.

| Change | Test |
|---|---|
| `<Menu>`/`<MenuItem>` declared | `TestDeclaredVocabularyMatchesTheCode` (through `ParsedBy`) |
| `ParsedBy` resolves to a real `Build` | same, via `checkPseudo`'s `Note` |
| palette excludes nested elements | `TestTheMenuVocabularyIsNotOfferedInThePalette` |
| `target()` reads the catalog | `TestASelectedMenuItemOffersItsAttributes`, `TestASelectedMenuOffersItsTitle` |
| `alt+enter` descends | `TestEnterDescendsIntoTheMenuVocabulary` |
| `Pseudo` blocks the mis-pairing | `TestThePointerCannotReachAMenuItem` |
| `checkAttrs` on `<Menu>` / `<MenuItem>` / a separator item | `TestAnUnknownMenuAttributeIsALoadError` |
| an undeclared read off a child element | `TestDeclaredVocabularyMatchesTheCode` (via `checkPseudoPool`) |
| a host pseudo-element under a non-`ModeRestricted` reader, all three ways `Pseudo` is true, and the no-`Build` shape | `TestAHostsPseudoElementIsCheckedWhereItsReaderSaysItBelongs` |
| a host pseudo-element that BUILDS keeps its `Name` and its attachments | `TestAHostPseudoElementThatBuildsKeepsWhatItBuildsWith` |
| the content remedy decided per attribute, asked of the document's own children | `TestTheContentRemedyIsDecidedPerAttribute` |
| `markNested` drops the `Pseudo` conjunct | `TestARestrictedContainerDoesNotHideARealElement` |
| `markNested` sets instead of assigning | `TestMarkNestedIsIdempotent` |
| `pairAgrees` asks the catalog per node | `TestARebuildDoesNotRebuildTheCatalogPerNode` |
| the host/child read split collapses | `TestAHostsOwnReadIsNotAChildsAttribute` |
| the child walk ignores the `generic` deny-list | `TestTheDenyListAppliesToTheChildWalk` |
| `Pseudo` derived from a nil `Proto` alone | `TestAHostElementWithNoProtoIsNotPseudo` |
| the `universal` skip applied to a pseudo-element | `TestAPseudoElementGetsNoUniversalPass` (and `Margin` on `<MenuItem>` in the real vocabulary) |
| an attached property accepted and dropped on a pseudo-element | `TestAPseudoElementRefusesAnAttachedProperty` |
| an unknown attribute reaching a declared surface but not an opaque one | `TestAnUnknownAttributeReachesAKnownPseudoSurfaceAndNotAnOpaqueOne` |
| the `ParsedBy` clause in the refusal's reader name | `TestTheParsedByFallbackNamesAHostRegisteredReader` |
| the reader named from the document's parent, not the alphabet | `TestTheReaderIsTheDocumentsParentAndNotTheAlphabetsFirst` |
| the content remedy withheld from an attached property | `TestARefusalPrescribesOnlyAPlaceThatExists` (its attached arm) |
| the helper idiom not counted as a read | `TestTheHelperIdiomIsAChildRead` |
| a pseudo-element's own `Build` not scanned | `TestAPseudoElementsOwnBuildIsScanned` |
| `specOf` rebuilds the catalog | `TestAttrRowsDoesNotRebuildTheCatalog` |
| a held attribute fault dropped where the build returns clean | `TestADeferralBuysNoSilenceWhereNoDiagnosisFollows` |
| the layout surface refused on a def whose axes cannot be derived | `TestTheDesignerAndTheLoaderAgreeAboutAnUnknowableDef` |
| a layout attribute accepted and dropped on a component with no `Layout` | `TestAnUnknowableDefThatBuildsNoLayoutIsRefusedByName` |

The palette test asserts the **derivation** rather than three names: every
element some other entry restricts itself to is absent, and every restricted
container not itself excluded is present. A fourth nested element is covered
by the same loop.

## The gesture opened a paste path, and that was the regression

`alt+enter` is the first way to *select* a `<Menu>`, `<MenuItem>` or
`<Tab>` — the feature. Selection is also the entry condition for `y`,
`ctrl+x` and `p`, and nothing on the paste path knew about `Nested`:

- `canHold` answers from the **parent's** `Children.Mode` alone, so its
  permissive tail made `canHold("Canvas", "MenuItem")` true;
- `planAdd`'s root fallback was unguarded, so fixing `canHold` alone
  still landed the node at the root;
- `insertSubtree` was **not** transactional, where `addSelected`,
  `promoteSelected` and `demoteSelected` all revert on `docRoot == nil`.

Measured before the fix, for all three nested elements:

```
canHold(Canvas, MenuItem) = true  [Nested=true]
status="pasted <MenuItem>" docRoot==nil? true
```

The status line reported success, `docRoot` was nil, and click-to-select
was dead for the **whole** document while the last good tree stayed on
screen looking pressable — [#403](https://github.com/WonderForgeLabs/gooey/issues/403)'s
exact failure mode, reached through a gesture this change opened.
`ElementSpec.Nested` is the answer at all three sites, and its own doc
comment already stated the rule: legal only inside a parent that names
it. Pinned by
`TestPastingANestedElementIsRefusedRatherThanKillingTheDocument` (all
three elements) and, separately, by
`TestPastingIntoAContainerThatRefusesItRevertsTheDocument` — the two
watch different seams, since the `canHold` gate makes the nested case
unreachable and so can never exercise the revert.

## The allocation pin is differential, and the absolute one was wrong twice

Both allocation tests started as absolute ceilings and both were
corrected. `TestAttrRowsDoesNotRebuildTheCatalog` read `ceiling = 135`
against a measured 90, which looks like generous headroom and is not: the
cost is per attribute **kind**, roughly 18 allocations for a
`MenuItem`-shaped attribute against 1.6 for a layout row. So 45 of
headroom is about two and a half more `<MenuItem>` attributes — and
[#400](https://github.com/WonderForgeLabs/gooey/issues/400), the next PR
in this stack, adds `Icon` to `<MenuItem>` and takes it to ~108. The
failure would have landed in a nested module CI only vets, in a file
named for menu vocabulary, on a change that added an attribute.

An absolute ceiling is also the wrong instrument for the claim. What is
being asserted is that a `Catalog()` read scales with **catalog size**
and row-building does not, so the test registers K and 2K synthetic
elements and asserts the per-element slope is ~0. Measured: 90 allocations
at 40 elements and 90 at 80 (0.00 per element); restoring the `Catalog()`
call in `specOf` gives 220 and 262 — a slope of 1.05, which is what a
per-element rebuild looks like. That form is invariant to the row cost
entirely, so no future attribute on `<MenuItem>` can break it.

## Review history

The round-by-round record lives here rather than in the source comments,
which is where it had accumulated: across the non-test files this change
touches, 20 comment lines were review narration ("raised in round 4", "my
first ceiling was 20") rather than the *why* whose violation is silent.
CLAUDE.md asks for the second and this document is the place for the
first.

- **Palette vs catalog, three sites.** `target()` was corrected first,
  `grantOf` two rounds later "one line away and missed", and `specFor`
  (now `specOrBare`) two rounds after that. Each asks what may be **SET**
  and each was answering from `ed.palette`, which is what may be
  **PLACED**. Three separate discoveries of one distinction is the
  argument for `specOf` being the single lookup.
- **The deny-list hoist.** `scanChildAttrs` was corrected first; `scan`
  and `scanWith` kept the original ordering for two more rounds. The
  fixture that pinned the fix reached only `scan`, so mutating
  `scanWith`'s copy was silent until a second fixture put the denied call
  one level down.
- **`allowed["Name"] = false` vs. omitting the key.** The map's contract
  is absent-means-disallowed; a `false` value refused correctly while
  `suggest()`, which ranges over keys, went on advertising `Name` on the
  element that had just started refusing it.

