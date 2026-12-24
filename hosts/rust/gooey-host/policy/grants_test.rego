package gooey.packs_test

import data.gooey.packs
import rego.v1

grants := [
	{"package": "a", "capability": "env", "scope": ["HOME", "USER"]},
	{"package": "sha256:d", "capability": "env", "scope": ["TERM"]},
	{"package": "empty", "capability": "env", "scope": []},
]

ask(name, resource) := {"package": name, "digest": "sha256:x", "capability": "env", "resource": resource}

test_a_granted_name if packs.allow with input as ask("a", "USER") with data.grants as grants

test_another_name if not packs.allow with input as ask("a", "AWS_SECRET_ACCESS_KEY") with data.grants as grants

test_another_package if not packs.allow with input as ask("b", "HOME") with data.grants as grants

test_loading_with_a_grant if packs.allow with input as ask("a", null) with data.grants as grants

test_loading_without_a_grant if not packs.allow with input as ask("b", null) with data.grants as grants

test_another_capability if {
	not packs.allow with input as object.union(ask("a", "HOME"), {"capability": "net"}) with data.grants as grants
}

test_a_grant_by_digest if {
	packs.allow with input as object.union(ask("b", "TERM"), {"digest": "sha256:d"}) with data.grants as grants
}

test_an_empty_scope_is_nothing if {
	not packs.allow with input as ask("empty", "ANY") with data.grants as grants
	not packs.allow with input as ask("empty", null) with data.grants as grants
}

test_no_grants if not packs.allow with input as ask("a", "HOME") with data.grants as []

test_no_data if not packs.allow with input as ask("a", "HOME")
