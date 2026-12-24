"""windows-kit-stocks.py IN OUT: the stocks page for the kit, which opens with a
double-click and so with no --allow. This build's gooey also lets a page name
the hosts it asks (Hosts), which main does not have; the kit's copy uses that."""
import sys

page = open(sys.argv[1], encoding="utf-8").read()
for old, new in [
    ('xmlns:net="gooey.dev/packs/net"', 'xmlns:net="gooey.dev/handlers/net"'),
    ('<Package Id="gooey.dev/packs/net" Mode="wasm" Source="net.wasm" Digest="@net@"/>',
     '<Package Id="gooey.dev/handlers/net" Hosts="api.coingecko.com"/>'),
    ("""A page
     can't allow itself the network, so you allow this one address when you
     start gooey: hosts/README.md has the command, and so does the error
     without it.""", """The
     page reaches that one address and no other: Hosts below names it."""),
]:
    if page.count(old) != 1:
        sys.exit(f"windows-kit-stocks.py: {sys.argv[1]} holds {old!r} {page.count(old)} times, not once")
    page = page.replace(old, new)
open(sys.argv[2], "w", encoding="utf-8").write(page)
