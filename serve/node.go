package serve

import "github.com/WonderForgeLabs/gooey"

// Node is one node of the semantic tree a server sends a client: a
// component's Semantics plus a stable ID, the Actions a client may take
// on it, and its child nodes.
//
// ID is deterministic: the same markup and values build the same IDs
// (see Tree). Value, Hints and Style are the component's Semantics
// fields; Hints is a fresh map per node, so changing it changes no
// other node. An empty child list is always nil.
type Node struct {
	ID       string
	Role     gooey.Role
	Name     string
	Value    any
	States   gooey.States
	Hints    map[string]any
	Actions  []Action
	Style    string
	Children []*Node
}

// Action is one thing a client may do to a node.
//
// Kind "invoke" runs a bound command; Name is the component's command
// field ("Click" on a Button, "Activate" on an ItemsView item). Kind
// "set" is an input that takes a set_value; Name is the property the
// value is written to ("Text", "Checked", "Selected").
type Action struct {
	Kind string
	Name string
}

// The action kinds.
const (
	ActionInvoke = "invoke"
	ActionSet    = "set"
)
