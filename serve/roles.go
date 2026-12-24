// Package serve holds what a server needs to serve a Gooey page to a
// semantic client: the role set, the surface kinds, markup validation,
// the semantic tree and its diffs, and the headless Session that applies
// a client's acts.
//
// Sessions share the process's property graph, which package prop does
// not lock: every session's graph work holds one process-wide lock. No
// other property graph work may run in the same process while sessions
// run, such as a terminal App or a control.v1 server
// (WonderForgeLabs/gooey#607). Config.OnCommand runs after that lock is
// released, so it must not read prop properties either; it gets its
// arguments as strings.
package serve

import "github.com/WonderForgeLabs/gooey"

// RoleSetVersion is the version of the role set a client must draw in
// full. A new role, hint or style token is a new version. Version 2 has the
// roles and hints of version 1 (docs/specs/2026-12-19-role-set-v1.md) and
// adds the style tokens (docs/specs/2026-12-24-role-set-v2.md).
const RoleSetVersion = 2

// StyleTokens returns every style token: what Node.Style may hold. The
// slice is a new copy on each call.
func StyleTokens() []string {
	return []string{gooey.StyleAccent, gooey.StyleMuted, gooey.StyleSuccess, gooey.StyleWarn, gooey.StyleFault}
}

// RoleSetV1 returns every role of version 1, which are those of version 2
// too. The slice is a new copy on
// each call, so a caller may change it.
func RoleSetV1() []gooey.Role {
	return []gooey.Role{
		gooey.RoleStack, gooey.RoleGrid, gooey.RoleGroup, gooey.RoleTabs,
		gooey.RoleTab, gooey.RoleText, gooey.RoleButton, gooey.RoleCheck,
		gooey.RoleChoice, gooey.RoleField, gooey.RoleImage, gooey.RoleProgress,
		gooey.RoleList, gooey.RoleItem,
	}
}

// Kind is the kind of surface a served document is.
type Kind string

const (
	// KindPage is a full page.
	KindPage Kind = "page"
	// KindSheet is a page that a client shows over another.
	KindSheet Kind = "sheet"
	// KindNotification is a notification: a title, an optional body, and
	// at most one image, one progress bar and three buttons (Validate).
	KindNotification Kind = "notification"
)
