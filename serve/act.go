package serve

import (
	"fmt"
	"strconv"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/prop"
)

// Act is one thing a client did on a surface. Exactly one of Invoke,
// SetValue, CapabilityResult and Dismissed is set.
//
// Invoke names an "invoke" action of the node ("Click", "Activate").
// SetValue is the new value of the node's "set" action, as a string.
// CapabilityResult answers a CapabilityRequest. Dismissed says the
// client closed the surface; the session changes nothing for it.
// RevisionSeen is the revision the client drew when it acted.
type Act struct {
	SurfaceID        string
	RevisionSeen     int64
	NodeID           string
	Invoke           string
	SetValue         *string
	CapabilityResult *CapabilityResult
	Dismissed        bool
}

// CapabilityResult is a client's answer to a CapabilityRequest.
type CapabilityResult struct {
	RequestID, Value string
}

// Result is what an act did. Revision is the session's revision after
// it; Ops turn the tree at the previous revision into the tree at this
// one; Requests are the capability requests the act made. Snapshot is
// set only when the act was refused as stale.
type Result struct {
	Revision int64
	Ops      []Op
	Requests []CapabilityRequest
	Snapshot *Node
}

// Apply applies a to the surface.
//
// An act whose node is not in the current tree is refused: the Result
// holds the current snapshot and revision, and the error is ErrStale.
// An act on a node that is in the tree applies whatever its
// RevisionSeen. Invoke runs the node's bound command; a serve:Command
// calls Config.OnCommand, and a capability command makes a
// CapabilityRequest. SetValue converts the string to the bound
// property's type (strconv.ParseBool for Checked, strconv.Atoi for
// Selected) and refuses one that does not parse, or a Selected index
// outside the component's choices, writing nothing. A
// CapabilityResult delivers its Value into the request's `into` target,
// once, whatever NodeID says; an unknown or answered request ID is
// ErrUnknownRequest.
//
// Each act that changes the tree or makes capability requests moves the
// revision on by one and returns the diff. An act that would hold more
// than MaxPendingRequests unanswered requests makes no new one and
// returns an error. The serve:Commands an act fired call OnCommand after
// the act's graph work, in order; the first error is returned with the
// act's Result.
func (s *Session) Apply(a Act) (Result, error) {
	var res Result
	var err error
	var calls []commandCall
	if rerr := s.run(func() {
		s.actNode, s.actErr, s.calls = a.NodeID, nil, nil
		res, err = s.apply(a)
		if err == nil {
			err = s.actErr
		}
		calls = s.calls
		s.actNode, s.actErr, s.calls = "", nil, nil
	}); rerr != nil {
		return Result{}, rerr
	}
	for _, c := range calls {
		if cerr := s.cfg.OnCommand(s.id, c.name, c.args); cerr != nil && err == nil {
			err = cerr
		}
	}
	return res, err
}

func (s *Session) apply(a Act) (Result, error) {
	if a.SurfaceID != s.id {
		return Result{}, fmt.Errorf("serve: the act is for surface %q; this session serves %q", a.SurfaceID, s.id)
	}
	kinds := 0
	for _, set := range []bool{a.Invoke != "", a.SetValue != nil, a.CapabilityResult != nil, a.Dismissed} {
		if set {
			kinds++
		}
	}
	if kinds != 1 {
		return Result{}, fmt.Errorf("serve: an act needs exactly one of invoke, set_value, capability_result and dismissed; it has %d", kinds)
	}
	if a.Dismissed {
		return Result{Revision: s.rev}, nil
	}
	if a.CapabilityResult != nil {
		t, ok := s.pending[a.CapabilityResult.RequestID]
		if !ok {
			return Result{Revision: s.rev}, fmt.Errorf("%w: %q", ErrUnknownRequest, a.CapabilityResult.RequestID)
		}
		delete(s.pending, a.CapabilityResult.RequestID)
		t.Deliver(a.CapabilityResult.Value)
		s.settle()
		return s.commit(), nil
	}

	// The act names a node of the tree last sent. s.targets are that
	// tree's, and every act and capability result commits, so they are the
	// graph's as it is now and the act builds the tree once, in commit.
	// The exception is a handler's result that arrived between two acts
	// (dirty): the targets are then read again, or the act would run on
	// the row that moved into the old slot, or on a control that is gone.
	// s.tree stays the tree last sent, so commit's diff covers that result.
	s.deliver()
	tree := s.tree
	if s.dirty {
		tree, s.targets = treeAndTargets(s.root, s.names)
	}
	if findNode(tree, a.NodeID) == nil {
		return s.stale()
	}
	t, ok := s.targets[a.NodeID]
	if !ok {
		return Result{Revision: s.rev}, fmt.Errorf("serve: node %q has no action", a.NodeID)
	}
	if t.node.States.Disabled {
		return Result{Revision: s.rev}, fmt.Errorf("serve: node %q is disabled", a.NodeID)
	}

	if a.Invoke != "" {
		if !hasAction(t.node, ActionInvoke, a.Invoke) {
			return Result{Revision: s.rev}, fmt.Errorf("serve: node %q has no invoke action %q", a.NodeID, a.Invoke)
		}
		err := invoke(t)
		s.settle()
		return s.commit(), err
	}

	name := setName(t.node)
	if name == "" {
		return Result{Revision: s.rev}, fmt.Errorf("serve: node %q takes no value", a.NodeID)
	}
	if err := setValue(t.c, name, *a.SetValue); err != nil {
		return Result{Revision: s.rev}, fmt.Errorf("serve: node %q: %w", a.NodeID, err)
	}
	s.settle()
	return s.commit(), nil
}

// stale refuses an act on a node that is not in the tree last sent. The
// tree as it is now becomes the current tree, at a new revision when it
// differs from the one last sent.
func (s *Session) stale() (Result, error) {
	s.refresh()
	return Result{Revision: s.rev, Snapshot: s.tree}, ErrStale
}

// refresh reads the tree as it is now, and moves the revision on when it
// differs from the one last sent.
func (s *Session) refresh() {
	now, targets := treeAndTargets(s.root, s.names)
	if len(Diff(s.tree, now)) > 0 {
		s.tree = now
		s.rev++
	}
	s.targets, s.dirty = targets, false
}

// commit reads the tree after an act, moves the revision on when the
// tree changed or the act made requests, and returns the diff.
func (s *Session) commit() Result {
	now, targets := treeAndTargets(s.root, s.names)
	ops := Diff(s.tree, now)
	reqs := s.requests
	s.requests = nil
	if len(ops) > 0 || len(reqs) > 0 {
		s.rev++
	}
	s.tree, s.targets, s.dirty = now, targets, false
	return Result{Revision: s.rev, Ops: ops, Requests: reqs}
}

func findNode(n *Node, id string) *Node {
	if n == nil {
		return nil
	}
	if n.ID == id {
		return n
	}
	for _, c := range n.Children {
		if f := findNode(c, id); f != nil {
			return f
		}
	}
	return nil
}

func hasAction(n *Node, kind, name string) bool {
	for _, a := range n.Actions {
		if a.Kind == kind && a.Name == name {
			return true
		}
	}
	return false
}

func setName(n *Node) string {
	for _, a := range n.Actions {
		if a.Kind == ActionSet {
			return a.Name
		}
	}
	return ""
}

// invoke runs t's command the way the terminal does: an item activation
// selects the item first.
func invoke(t actTarget) error {
	switch c := t.c.(type) {
	case *components.Button:
		if !gooey.CanExecute(c.Click) {
			return fmt.Errorf("serve: the command cannot run now")
		}
		c.Click.Run()
	case *components.ItemsView:
		if !gooey.CanExecute(c.Activate) {
			return fmt.Errorf("serve: the command cannot run now")
		}
		if c.Selected != nil && c.Selected.Settable() && c.Selected.Get() != t.item {
			c.Selected.Set(t.item)
			if gooey.CanExecute(c.SelectionChanged) {
				c.SelectionChanged.Run()
			}
		}
		c.Activate.Run()
	default:
		return fmt.Errorf("serve: %T has no command", t.c)
	}
	return nil
}

// setValue writes v, converted, to c's property name, through the
// component's own setter where it has one so its Changed command runs.
func setValue(c gooey.Component, name, v string) error {
	switch x := c.(type) {
	case *components.TextBox:
		if err := settable(x.Text, "Text"); err != nil {
			return err
		}
		if x.Text.Get() != v {
			x.Text.Set(v)
			if gooey.CanExecute(x.Changed) {
				x.Changed.Run()
			}
		}
		return nil
	case *components.Checkbox:
		b, err := parseBool(v)
		if err != nil {
			return err
		}
		if err := settable(x.Checked, "Checked"); err != nil {
			return err
		}
		x.Checked.Set(b)
		return nil
	case *components.Toggle:
		b, err := parseBool(v)
		if err != nil {
			return err
		}
		if err := settable(x.Checked, "Checked"); err != nil {
			return err
		}
		x.SetChecked(b)
		return nil
	case *components.Segmented:
		n := x.Count
		if x.Child == nil {
			n = 0
			if x.Options != nil {
				n = len(x.Options.Get())
			}
		}
		i, err := parseIndex(v, n)
		if err != nil {
			return err
		}
		if err := settable(x.Selected, "Selected"); err != nil {
			return err
		}
		x.Select(i)
		return nil
	case *components.Tabs:
		i, err := parseIndex(v, len(x.Items))
		if err != nil {
			return err
		}
		if err := settable(x.Selected, "Selected"); err != nil {
			return err
		}
		x.Select(i)
		return nil
	case *components.ItemsView:
		n := 0
		if x.Items != nil {
			if src := x.Items.Get(); src != nil {
				n = src.Len()
			}
		}
		i, err := parseIndex(v, n)
		if err != nil {
			return err
		}
		if err := settable(x.Selected, "Selected"); err != nil {
			return err
		}
		if x.Selected.Get() != i {
			x.Selected.Set(i)
			if gooey.CanExecute(x.SelectionChanged) {
				x.SelectionChanged.Run()
			}
		}
		return nil
	}
	return fmt.Errorf("%T takes no value for %s", c, name)
}

func settable[T any](p *prop.Property[T], name string) error {
	if p == nil || !p.Settable() {
		return fmt.Errorf("%s is not a settable binding", name)
	}
	return nil
}

func parseBool(v string) (bool, error) {
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%q is not a bool", v)
	}
	return b, nil
}

// parseIndex parses v as an index into n choices.
func parseIndex(v string, n int) (int, error) {
	i, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%q is not an index", v)
	}
	if i < 0 || i >= n {
		return 0, fmt.Errorf("index %d is outside the %d choices", i, n)
	}
	return i, nil
}
