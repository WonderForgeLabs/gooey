# The default policy for what a WASM pack may reach: exactly what its
# package was granted (docs/specs/2026-12-24-gooey-pack-grants.md).
#
# The host asks it once for each capability a pack imports, when the pack
# loads (input.resource is null), and once for each use, when the pack
# makes it. build.sh compiles this file to grants.wasm, which gooey-host
# embeds.
#
# input.package     the package's Id in the document
# input.digest      the digest of the pack's file, "sha256:<hex>"
# input.capability  "env", "fs", "net", "exec" or "pack"
# input.resource    what the pack asks for: for env, the variable's name;
#                   for fs, the directory as the grant writes it; for net,
#                   the request's origin, "https://host[:port]"; for exec,
#                   the command's name; for pack, the Id or the digest of
#                   the package it calls
# input.arguments   for exec, what the page adds after the command's own
#                   arguments; null for the rest
# data.grants       [{"package", "capability", "scope": [resource, ...]}];
#                   for exec also "command": {"program", "args", "more"}
package gooey.packs

import rego.v1

default allow := false

allow if {
	some grant in data.grants
	for_this_package(grant)
	grant.capability == input.capability
	in_scope(grant)
}

# A grant names the package by its Id or by the digest of its file.
for_this_package(grant) if grant.package == input.package

for_this_package(grant) if grant.package == input.digest

in_scope(grant) if input.resource in grant.scope

# At load the question is whether there is anything the pack may use.
in_scope(grant) if {
	input.resource == null
	count(grant.scope) > 0
}
