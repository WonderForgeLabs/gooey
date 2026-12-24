# The WASM demo

A page you type into, where every result comes from a WebAssembly module,
and a script that checks that it does.

```sh
hosts/demo/run.sh            # build, then open the page
hosts/demo/run.sh sandbox    # the same, with packs that misbehave
hosts/demo/run.sh reach      # packs that reach outside the page, as far as allowed
hosts/demo/prove.py          # check it, after a build
```

`build.sh` needs what `hosts/player/build.sh` needs (Go 1.27.1 or later and
componentize-go v0.5.4 on `PATH`), cargo and Python 3. `prove.py` also needs
tmux, and `wasm-tools` and `wasmtime` from crates.io to look at the modules
with programs that are not ours.

## One file for any system

`gooey-demo` (`hosts/rust/gooey-demo`) is the same demo with the player,
the packs and the pages inside it, so it runs with nothing beside it:

```sh
gooey-demo            # the page
gooey-demo sandbox    # the page whose packs misbehave
gooey-demo reach      # the page whose packs reach outside it
gooey-demo prove      # the checks that need no other program
gooey-demo files DIR  # write the pages and the packs to DIR
```

The `Demo binaries` workflow builds it for Windows, macOS and Linux, on x64
and arm64, from one set of modules. On each system it runs `prove` and
types into the live page (`live.py`, or `live.ps1` in a Windows console)
before it uploads the file. The files are not signed.

## What runs

```
your keys -> gooey (Rust, wasmtime) -> player.wasm   Gooey itself: layout, bindings, drawing
                    ^                      |
                    |                      | gooey:host/packs
                    +----------------------+
                    |
                    +-> str.wasm, sets.wasm          {{str:Upper .Who}} and the rest
```

The `.wasm` files are the real ones: the player that `gooey` embeds
and the packs `hosts/packs` builds, with nothing changed for the demo. The
page declares each pack by its sha256 digest.

`GOOEY_TRACE_PACKS=FILE` makes `gooey` write one line per call into a pack:
the arguments, the answer, and the fuel wasmtime counted. It holds what is
typed into the page, so it is off unless set.

## The page that reaches outside

`reach.gooey` has five packs, and four of them ask for something that is
not the page's:

| Box | It may | Try |
| --- | --- | --- |
| `env.wasm` | read `USER` and `USERNAME` | |
| `fs.wasm` | read the folder the page is in | the folder `..` |
| `net.wasm` | fetch from one site | an address on another |
| `exec.wasm` | run `whoami` and one slow command | typing at the top while it runs |

The page cannot allow itself any of it. `gooey-demo reach` does, or
`run.sh` with `gooey --allow`: opened with neither, the page is refused
and the message says which argument is missing. `gooey-demo reach URL`
allows the site of `URL` instead of `api.github.com`.

`live.py GOOEY_DEMO reach` (and `live.ps1 -Reach`) presses each button and
reads the screen: what is allowed works, what is not is refused, and typing
goes on while the slow command runs. The web servers it uses are its own
(`site_for_demo.py`); the one that was not allowed counts its requests, and
must have none. `the_reach_demo_works_in_a_window`
(`hosts/rust/gooey-host/tests/player.rs`) clicks the same buttons on the tree
the window draws, without opening a window.

## What `prove.py` checks

| Question | Check |
| --- | --- |
| Is it WASM? | `wasm-tools` validates each module and lists its imports and exports. A stock `wasmtime` runs the packs with none of Gooey's code and gets the same answers. |
| Is Gooey's UI native code? | The player is found byte for byte inside `gooey`, and the rest of that binary names no Gooey component. |
| Does the page use the modules? | Typing makes new calls into `str.wasm`, and none into `sets.wasm`. Each uses fuel, and a longer text uses more. |
| What if a module changes? | Three bytes written over the ellipsis in the compiled `str.wasm` change the `Truncate` row and no other. One byte written over the player inside `gooey` changes how the checkbox is drawn. |
| What if one is missing or altered? | No `str.wasm`, one flipped bit, or a pack left undeclared: the page does not open, and the error says why. |
| Can a pack hurt the page? | A pack that loops, one that panics and one that eats memory each become an `ERROR:` in their own row, and typing still works. |

What each check saw is saved under `target/evidence`: the screens as tmux
drew them, the trace, and each module's interface.

The checks can fail: on a copy of the page that draws the same screen with
the player's own `str` and `sets` instead of the packs, 7 of the 19 fail
(measured 2026-12-23).

## What it does not show

- **The window.** This is the terminal, and `build.sh` builds `gooey`
  without its window. `gooey --engine web` shows the same page in one, with
  a switch for native controls, which a terminal has none of
  ([hosts/README.md](../README.md)).
- **The whole of the player's own code in WASM, function by function.** The
  checkbox check shows that the bytes in `player.wasm` draw the page. It
  does not trace calls inside the player.
- **That the trace is honest.** `gooey` writes it. The checks that alter a
  module do not rely on it.
- **That a rebuild gives the same digests everywhere.** On one machine, the
  packs built from two directories were the same bytes (2026-12-23) and the
  player was not: its build keeps the directory's path. No second machine
  was compared. `build.sh` fills in the digests of what it just built.
- **Every misuse.** The packs' limits have their own tests
  (`hosts/rust/gooey-host/tests/packs.rs`).

The player holds a `str` and a `sets` of its own, under
`gooey.dev/handlers/`. The page does not name them, and the undeclared-pack
check shows that they do not stand in for the packs.
