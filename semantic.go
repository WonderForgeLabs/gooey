package gooey

// Role says what a component is for, independent of how it is drawn. A
// semantic client (React, MAUI) maps a role to its own native widget.
type Role string

const (
	RoleNone     Role = ""
	RoleStack    Role = "stack"
	RoleGrid     Role = "grid"
	RoleGroup    Role = "group"
	RoleTabs     Role = "tabs"
	RoleTab      Role = "tab"
	RoleText     Role = "text"
	RoleButton   Role = "button"
	RoleCheck    Role = "check"
	RoleChoice   Role = "choice"
	RoleField    Role = "field"
	RoleImage    Role = "image"
	RoleProgress Role = "progress"
	RoleList     Role = "list"
	RoleItem     Role = "item"
)

// States are the flags a client shows or announces. Invalid is the
// validation message; empty means valid.
type States struct {
	Disabled, Checked, Selected, Busy bool
	Invalid                           string
}

// Semantics is one component's meaning: its role, accessible Name, current
// Value, States, role-specific Hints and optional Style class. Hints keys
// are plain strings so the tree serializes without reflection.
//
// Only some Value types reach the control plane: string, int, int64, bool
// and float64 as scalars, and map[string]any as JSON. Any other Value
// (float32, int32, a slice, a map that does not marshal) is dropped, and
// the node reports no value.
type Semantics struct {
	Role   Role
	Name   string
	Value  any
	States States
	Hints  map[string]any
	Style  string
}

// Semantic is the optional interface a component implements to take part
// in the semantic tree. It is read outside any evaluation context, so
// property Gets in it are plain reads.
type Semantic interface{ Semantics() Semantics }

// SemanticsOf returns c's semantics, or a RoleNone value when c does not
// implement Semantic.
func SemanticsOf(c Component) Semantics {
	if s, ok := c.(Semantic); ok {
		return s.Semantics()
	}
	return Semantics{Role: RoleNone}
}
