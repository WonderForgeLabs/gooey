package serve

import (
	"fmt"
	"strconv"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
)

// CapabilityRequest asks the client to run a device capability for a
// node, then answer with a CapabilityResult carrying RequestID.
//
// Capability is the capability's name from the client's hello and Fn
// the function the markup called. Args are the call's arguments as they
// read when the node was invoked: {{nfc:Read `ntag` | into .Tag}} gives
// Capability "nfc", Fn "Read" and Args ["ntag"].
type CapabilityRequest struct {
	RequestID, Capability, Fn, NodeID string
	Args                              []string
}

// serveNamespace is the ServeURI provider: {{serve:Command `name` …}}
// queues a call of Config.OnCommand with the surface ID, the name and
// the other arguments as they read when the node is invoked. Apply makes
// the call after the act's graph work.
type serveNamespace struct{ s *Session }

func (n serveNamespace) NewCommand(c *markup.Call) (gooey.Command, error) {
	if c.Fn != "Command" {
		return nil, fmt.Errorf("unknown function %q; the serve namespace provides: Command", c.Fn)
	}
	if len(c.Args) < 1 {
		return nil, fmt.Errorf("Command needs at least the command name, e.g. {{serve:Command `approve`}}")
	}
	if n.s.cfg.OnCommand == nil {
		return nil, fmt.Errorf("serve:Command needs the host's Config.OnCommand")
	}
	s, args := n.s, c.Args
	return func() {
		vals := make([]string, len(args)-1)
		for i, a := range args[1:] {
			vals[i] = a.String()
		}
		s.calls = append(s.calls, commandCall{name: args[0].String(), args: vals})
	}, nil
}

// capabilityNamespace is the proxy namespace of one capability the
// client listed. Invoking one of its commands makes a CapabilityRequest
// that holds the call's `into` target until the client answers. Answers
// come in any order, and the target keeps the one to the last request
// (markup.Target.ForCall).
type capabilityNamespace struct {
	s    *Session
	name string
}

func (n capabilityNamespace) NewCommand(c *markup.Call) (gooey.Command, error) {
	s, name, fn, args, target := n.s, n.name, c.Fn, c.Args, c.Target
	return func() {
		if len(s.pending) >= MaxPendingRequests {
			if s.actErr == nil {
				s.actErr = refuse("serve: %d capability requests are unanswered; %s:%s makes no new one", len(s.pending), name, fn)
			}
			return
		}
		vals := make([]string, len(args))
		for i, a := range args {
			vals[i] = a.String()
		}
		s.nextReq++
		id := strconv.FormatInt(s.nextReq, 10)
		r := CapabilityRequest{RequestID: id, Capability: name, Fn: fn, NodeID: s.actNode, Args: vals}
		s.pending[id] = pendingRequest{req: r, target: target.ForCall(), seq: s.nextReq}
		s.requests = append(s.requests, r)
	}, nil
}
