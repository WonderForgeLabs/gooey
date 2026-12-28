# The rules: what the code may count on

These hold everywhere in gooey, and most of its code is correct only because
they do. Each names the test that fails when it is broken, so a rule here is
one that CI keeps, in whichever module the test is. Where no test can see a
break, the rule says so: that is where a reviewer has to look.

What may import what is a page of its own, [the map](map.md). How the pieces
work is on their own pages, which [the overview](../architecture.md) lists.

## Rules

<!-- arch:rules -->

### Structure

**Imports follow the map.** Import only what the package's part may import, and only downwards. A layer that knows nothing of the ones above it can be read, tested and used alone.

- Checked by `internal/arch.TestImportsFollowTheMap`

**Heavy dependencies live in nested modules.** Put what needs an SDK or a protocol stack in a module of its own. An app that does not use it should not compile it.

- Checked by `internal/arch.TestImportsFollowTheMap`, `gooey.TestNestedModulesRequireResolvableGooeyVersions`
- **Not seen by a test.** The map names each part's dependencies. Whether a new one is heavy is for the reviewer of that line.

**No reflection.** Resolve bindings to typed handles as the page loads, through registries and type switches. It keeps a later compiler from markup to Go possible ([#59](https://github.com/WonderForgeLabs/gooey/issues/59)), and a wrong type is an error at load.

- Checked by `internal/arch.TestTheSourceFollowsTheRules`

**One place walks the children.** Leave walking the tree to the core. ChildComponents() is for the framework to call. Each walk needs its own bound against a tree that contains itself, and most of those outside the core have none.

- Checked by `internal/arch.TestTheSourceFollowsTheRules`, `gooey.TestEveryTreeWalkRefusesACycle`
- 12 exceptions, [below](#exceptions)

### Properties and the UI goroutine

**Only the UI goroutine touches a property.** From another goroutine, post a function with Dispatcher.Post, and read or set there. Properties have no lock, by design.

- Checked by `gooey.TestDispatcherMarshalsSetsOntoTheLoopGoroutine`, `gooey.TestEveryPostsRatherThanCalls`
- **Not seen by a test.** Nothing notices a Get or a Set on the wrong goroutine. CI runs some modules under the race detector, and that sees one only when a test makes it happen.

**The Get that runs is the subscription.** Read every property before an early return, and before && or ||. A Get that did not run this time leaves the dependencies, and the component goes deaf to it.

- Checked by `prop.TestConditionalDependenciesReRecord`
- **Not seen by a test.** The test pins how prop works. A component that reads too late is found by a test that counts its repaints.

**A stop closes and joins.** A stop waits for the goroutine that it ends. List each goroutine in Jobs, with what ends it. After Close nothing posts any more. A stop that only signals makes that true most of the time.

- Checked by `internal/arch.TestTheSourceFollowsTheRules`, `gooey.TestEveryStopIsABarrierNotASignal`, `gooey.TestDelaysStopIsABarrierNotASignal`
- **Not seen by a test.** The list says whether a goroutine is joined, and a reviewer reads it. gooey/leak fails a package's tests when one is left running. No test runs the signal handling of Windows.

### Layout and paint

**A parent lays out through MeasureChild and ArrangeChild.** Do not call a child's Measure or Arrange. Base.Arrange on yourself is fine. Those two apply margin, size, alignment and visibility. A direct call drops all four without a word.

- Checked by `internal/arch.TestTheSourceFollowsTheRules`
- 4 exceptions, [below](#exceptions)

**A component paints only its own cells.** Draw inside your bounds, and leave your children to paint themselves. Each Render is its own paint node, so a change repaints the components that read it and no more.

- Checked by `render.TestEveryWriterHonoursTheClipNotJustTheBuffer`, `components.TestComposerDamageIsPerComponent`

**The two ways to paint agree.** Change Composer and gooey.Compose together. Most component tests draw with Compose, and the screen is drawn by the Composer.

- Checked by `gooey.TestBothPaintPathsAgree`, `gooey.TestBothPaintPathsAgreeOnRanks`, `gooey.TestBothPaintPathsAgreeOnLeafOcclusion`

**Paint and the click use one order.** Raise something with Overlay and OverlayRank, never with a second list. What is on top has to be what the mouse hits.

- Checked by `gooey.TestARankOrdersHitTestingAsWellAsPaint`

**Widths are columns.** Measure with render.StringWidth, cut with render.ClipCols, write with Buffer.SetString. A wide character is one rune and two cells.

- Checked by `components.TestMeasureCountsColumnsNotRunes`, `gooey.TestNoLoopBuildsTextFromCellRunes`
- **Not seen by a test.** A component that counts runes is found only by a test that gives it wide text.

### Input

**An event is a gooey.Action.** Give an event field the type gooey.Action, and ask gooey.CanExecute before you offer it. An Action can say that it is disabled, and markup can bind one. A func() can do neither.

- Checked by `internal/arch.TestTheSourceFollowsTheRules`

**One stream of input.** Keys, mouse and paste arrive on the one channel of Screen.Events, in the order of the wire. Two channels could swap a click and the key before it.

- Checked by `term.TestEventsIsSingular`, `input.TestDecodeMixedStream`, `input.TestPasteKeepsTheKeysAroundItInOrder`

**Nothing calls Fd().** Reach the terminal's descriptor through SyscallConn().Control, as Screen.control does. Fd() makes the file blocking, and then nothing can end a read that waits.

- Checked by `internal/arch.TestTheSourceFollowsTheRules`, `term.TestFdDetachesTheFileFromThePoller`, `term.TestRestoreJoinsDecoderOnTTYAfterIoctls`

**Nothing reads a terminal that was given back.** Give the terminal back with Screen.Restore, which waits for the decoder. A reader that stays behind eats the keys of the shell, or of the program that has the terminal now.

- Checked by `term.TestRestoreJoinsDecoder`, `term.TestRestoreJoinsDecoderWithUnreadEvents`

### Markup

**A page fails as it loads.** Check names, types, arguments and namespaces in the build, not on the click. A page that loads has no surprise left in a button that nobody pressed yet.

- Checked by `markup.TestUnknownAttributeIsALoadError`, `markup.TestAnUnknownTextBindingIsALoadError`, `markup.TestEveryGooeyFileInTheRepoHasValidAttributes`

**Markup gets what the host registered.** Behavior that reaches outside comes from a namespace, and registering it is the grant. A page may be written by someone else.

- Checked by `markup.TestASealedContextIgnoresTheGlobalRegistries`, `serve.TestOpenRefusesUngrantedNamespaces`, `grpc.TestGrantRefusesValuesOutsideTheGrant`

**The control plane has one set of calls.** Add a call to control.Service. grpc and mcp only carry it. Two implementations would differ in what a grant lets through.

- Checked by `control.TestTheArchitectureDocListsEveryRemoteMethod`, `mcp.TestTheGRPCContractTableNamesEveryTool`

### Memory

**A list that shrinks lets go.** Clear a reused slice to its capacity when its elements hold references. x = x[:0] does not. What is left past the end keeps components and closures alive as long as their owner.

- Checked by `gooey.TestEveryReusedSliceThatHoldsAReferenceClearsToCap`

<!-- /arch:rules -->

## Exceptions

A check that reads the source knows these places by name. A new one fails the
test until it is listed here with its reason, and a listed one that is gone
fails it too. "Stays" means that the exception is right. An issue means that
the code is not, yet.

<!-- arch:sites -->

**One place walks the children**

| Where | Why | To remove |
|---|---|---|
| `findAdornmentLayer` in `components/adorn.go` | Finds the page's adornment layer. No bound of its own | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `inTree` in `components/adorn.go` | Asks whether an adornment's target still exists. No bound of its own | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `visiblyReachable` in `components/adorn.go` | Asks whether it is on screen. No bound of its own | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `contains` in `components/buttonbar.go` | Finds which button has the focus. No bound of its own | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `hasFocusStop` in `components/toast.go` | Asks whether a toast's content takes the focus. No bound of its own | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `findParent` in `control/markup.go` | Finds the container to patch. No bound of its own | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `collectSubtree` in `control/markup.go` | Collects what a patch removes. It stops at a component that it has met | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `childSlot` in `control/markup.go` | Counts one container's children. It walks nothing | stays |
| `Service.walk` in `control/snapshot.go` | Writes the tree for a client. Its bound is the depth that the caller asked for, if any | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `mirror` in `hosts/player/view/view.go` | Writes the tree for the page. It stops at gooey.MaxLayoutDepth | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `drawer.covered` in `hosts/player/view/desktop.go` | Walks beside the tree that mirror wrote, so it ends where that does | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |
| `childrenOf` in `serve/build.go` | The children for serve's tree of roles. No bound of its own | [#375](https://github.com/WonderForgeLabs/gooey/issues/375) |

**A parent lays out through MeasureChild and ArrangeChild**

| Where | Why | To remove |
|---|---|---|
| `MeasureChild` in `layout.go` | This is the call | stays |
| `ArrangeChild` in `layout.go` | This is the call | stays |
| `layoutTree` in `layout.go` | The root has no parent, and rootSlot applied its layout | stays |
| `editor.cellsThrough` in `apps/wysiwyg/drag.go` | Asks a Grid where its cells are, then puts back what it had | stays |

<!-- /arch:sites -->

## Goroutines

Every goroutine that gooey itself starts. Programs are not listed. "Who waits
for it" is the rule about stops: after the owner's stop has returned, the
goroutine is gone.

<!-- arch:jobs -->

| Started in | What it does | Ends with | Who waits for it |
|---|---|---|---|
| `Every` in `startable.go` | Posts a function at an interval | Its stop | The stop |
| `Delays.After` in `startable.go` | Posts a function once, after a delay | The delay, or the group's stop | The stop |
| `Dispatcher.Go` in `dispatch.go` | Runs a handler's work that must not outlive the app, such as a command | The work, or the end of App.Run | App.Run, until the companions' timeout. Nobody after the timeout. The app's error handler is told |
| `App.startSignals` in `signals_unix.go` | Posts each signal of the terminal | The end of App.Run | App.Run |
| `App.startSignals` in `signals_other.go` | Posts an interrupt | The end of App.Run | App.Run |
| `App.startSignals` in `signals_wasip1.go` | Asks the host for the terminal's size, and posts a change | The end of App.Run | App.Run |
| `App.gracefulExit` in `app.go` | Runs the app's shutdown hook | The hook | App.gracefulExit, until the hook's timeout. Nobody after the timeout: a hook that ignores its context may not keep the terminal |
| `App.startCompanions` in `companion.go` | Waits for a companion to exit, and posts it | The companion | App.Run, until the companions' timeout. Nobody after the timeout. App.CompanionLeaked says so |
| `funcCompanion.Start` in `companion.go` | Runs a companion that is a function | Its context | The companion's Wait |
| `cmdCompanion.Start` in `companion.go` | One waits for a companion that is a process, and one stops it | The process, killed after a grace | The companion's Wait |
| `Companion.Start` in `components/companion.go` | Waits for the process of a `<Companion>`, and posts its exit | The process | The stop, until its timeout. Nobody after the timeout. Companion.Leaked says so |
| `FileWatcher.Start` in `components/filewatcher.go` | Looks at the files' times, and posts a change | Its stop | The stop |
| `Screen.Events` in `term/term.go` | Decodes the terminal's input | Screen.Restore, which closes the terminal | Screen.Restore, until term.DecoderTimeout. Nobody after the timeout. Screen.DecoderLeaked says so |
| `DecodeEvents` in `term/keys.go` | Reads the terminal for the decoder | The terminal's close | The decoder, which reads until this ends |
| `Store.Start` in `settings/settings.go` | Saves the settings | Its stop, after one last save | The stop |
| `WatchAll` in `markup/usercontrol.go` | Looks at the page's files, and reports a change | Its stop | Nobody: the report may wait for the UI loop, and the loop is where stop is called. Watch drops a rebuild that comes after its stop |
| `Provider.get` in `handlers/net/net.go` | Sends one request, and posts the answer | The answer, or the client's timeout | Nobody: it ends with the process, and an answer that nobody waits for is dropped |
| `Provider.read` in `handlers/fs/fs.go` | Reads one file, and posts it | The read | Nobody: it ends with the process |
| `Provider.writeCmd` in `handlers/fs/fs.go` | Writes one file, and posts the result | The write | Nobody: it ends with the process |
| `Provider.runCommand` in `handlers/exec/exec.go` | Runs one command, and posts its output | The command, its timeout, or the end of App.Run | App.Run, through Dispatcher.Go |
| `Provider.run` in `handlers/exec/exec.go` | Waits for the command's process | The process, killed after its timeout or at the end of the app | Provider.run |
| `Provider.activity` in `handlers/temporal/temporal.go` | Starts one activity, and posts its result | The result, or the timeout | Nobody: it ends with the process. The activity runs on in Temporal |
| `WorkflowUI.signal` in `handlers/temporal/workflowui.go` | Sends one signal to a workflow | The send, or the timeout | Nobody: it ends with the process |
| `Open` in `serve/session.go` | Is a session's own UI goroutine | Session.Close | Session.Close |
| `Serve` in `serve/browser/serve_js.go` | Answers one control call of the page | The answer | Nobody: it runs in the page and ends with it. JavaScript cannot wait for it |
| `newView` in `serve/browser/view.go` | Applies a view's acts in order | The view's close | Nobody: the page calls close, and JavaScript cannot wait. A closed view sends nothing |
| `View.again` in `serve/browser/view.go` | Sends the whole tree once more | The send | Nobody: the page may ask while it is sent one, so this cannot wait |
| `Serve` in `grpc/server.go` | Accepts connections | Server.Close | Server.Close |
| `NewServeServer` in `grpc/serve.go` | Closes sessions that nobody uses | ServeServer.Close | ServeServer.Close |
| `sessionServer.Attach` in `grpc/session.go` | Reads the acts of one attached client | The client's stream | Nobody: its read ends only once Attach has returned |
| `broadcaster.deliver` in `grpc/session.go` | Delivers a count that a panic in OnSessions left behind | The delivery | Nobody: it starts while a panic unwinds, and the panic must go on |
| `Serve` in `mcp/mcp.go` | Accepts requests | Server.Close | Server.Close |
| `Run` in `hosts/player/view/view.go` | Passes the page's acts to the app, and frames to the page | The end of the app | Run |
| `events.start` in `hosts/player/packs/events.go` | Asks the host for answers of packs | The last answer | Nobody: a component has one program, and this ends with it |

<!-- /arch:jobs -->

## Changing it

The rules are `Topics` in `internal/arch/rules.go`, and the goroutines are
`Jobs` in `internal/arch/jobs.go`. Change them there, then write this page
again:

```sh
go test ./internal/arch -update
```

The checks read syntax, not types. `x.Measure(size)` counts as a parent that
lays out its child whatever `x` is, and a function value that is called
later is not seen.
