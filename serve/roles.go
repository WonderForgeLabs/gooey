// Package serve holds what a server needs to serve a Gooey page to a
// semantic client: the role set, the surface kinds, markup validation,
// the semantic tree and its diffs, and the headless Session that applies
// a client's acts.
package serve

import "github.com/WonderForgeLabs/gooey"

// RoleSetVersion is the version of the role set a client must draw in
// full. A new role or hint is a new version
// (docs/specs/2026-12-19-role-set-v1.md).
const RoleSetVersion = 1

// RoleSetV1 is every role of version 1.
var RoleSetV1 = []gooey.Role{
	gooey.RoleStack, gooey.RoleGrid, gooey.RoleGroup, gooey.RoleTabs,
	gooey.RoleTab, gooey.RoleText, gooey.RoleButton, gooey.RoleCheck,
	gooey.RoleChoice, gooey.RoleField, gooey.RoleImage, gooey.RoleProgress,
	gooey.RoleList, gooey.RoleItem,
}

// Kind is the kind of surface a served document is.
type Kind string

const (
	KindPage         Kind = "page"
	KindSheet        Kind = "sheet"
	KindNotification Kind = "notification"
)
