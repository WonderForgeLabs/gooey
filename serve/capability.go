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
// Capability is the capability's name from the client's hello. Args
// holds the function the markup called, then the call's arguments as
// they read when the node was invoked: {{nfc:Read `ntag` | into .Tag}}
// gives Capability "nfc" and Args ["Read", "ntag"].
type CapabilityRequest struct {
	RequestID, Capability, NodeID string
	Args                          []string
}

// serveNamespace is the ServeURI provider: {{serve:Command `name` …}}
// calls Config.OnCommand with the surface ID, the name and the other
// arguments as they read when the node is invoked.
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
		if err := s.cfg.OnCommand(s.id, args[0].String(), vals); err != nil {
			s.cmdErr = err
		}
	}, nil
}

// capabilityNamespace is the proxy namespace of one capability the
// client listed. Invoking one of its commands makes a CapabilityRequest
// that holds the call's `into` target until the client answers.
type capabilityNamespace struct {
	s    *Session
	name string
}

func (n capabilityNamespace) NewCommand(c *markup.Call) (gooey.Command, error) {
	s, name, fn, args, target := n.s, n.name, c.Fn, c.Args, c.Target
	return func() {
		vals := make([]string, 0, len(args)+1)
		vals = append(vals, fn)
		for _, a := range args {
			vals = append(vals, a.String())
		}
		s.nextReq++
		id := strconv.FormatInt(s.nextReq, 10)
		s.pending[id] = target
		s.requests = append(s.requests, CapabilityRequest{RequestID: id, Capability: name, NodeID: s.actNode, Args: vals})
	}, nil
}
