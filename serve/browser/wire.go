package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/serve"
)

// The messages between the program and its page are those of
// gooey.serve.v1, in the proto JSON mapping, so there is one contract for
// a page whose engine is here and one whose engine is on a server. They
// are written by hand because generated messages would bring the protobuf
// runtime into a file that every visitor downloads. The grpc module checks
// them against the generated ones (grpc/browserwire_test.go).

type jsonNode struct {
	ID       string           `json:"id,omitempty"`
	Role     string           `json:"role,omitempty"`
	Name     string           `json:"name,omitempty"`
	Value    typed            `json:"value,omitempty"`
	States   jsonStates       `json:"states"`
	Hints    map[string]typed `json:"hints,omitempty"`
	Actions  []jsonAction     `json:"actions,omitempty"`
	Style    string           `json:"style,omitempty"`
	Children []jsonNode       `json:"children,omitempty"`
}

type jsonStates struct {
	Disabled bool   `json:"disabled,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Selected bool   `json:"selected,omitempty"`
	Busy     bool   `json:"busy,omitempty"`
	Invalid  string `json:"invalid,omitempty"`
}

type jsonAction struct {
	Kind string `json:"kind,omitempty"`
	Name string `json:"name,omitempty"`
}

// typed is a gooey.control.v1.TypedValue: one key, the case it holds.
type typed map[string]any

type jsonOp struct {
	Op     string         `json:"op"`
	ID     string         `json:"id,omitempty"`
	Parent string         `json:"parent,omitempty"`
	Index  int            `json:"index,omitempty"`
	Node   *jsonNode      `json:"node,omitempty"`
	Fields map[string]any `json:"fields,omitempty"`
}

type jsonRequest struct {
	RequestID  string   `json:"requestId,omitempty"`
	Capability string   `json:"capability,omitempty"`
	Fn         string   `json:"fn,omitempty"`
	NodeID     string   `json:"nodeId,omitempty"`
	Args       []string `json:"args,omitempty"`
}

type jsonSnapshot struct {
	Surface  jsonSurface   `json:"surface"`
	Node     *jsonNode     `json:"node,omitempty"`
	Revision int64         `json:"revision,string"`
	Requests []jsonRequest `json:"requests,omitempty"`
}

type jsonSurface struct {
	ID      string `json:"id,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Version int64  `json:"version,string"`
}

type jsonDiff struct {
	SurfaceID    string        `json:"surfaceId,omitempty"`
	FromRevision int64         `json:"fromRevision,string"`
	ToRevision   int64         `json:"toRevision,string"`
	Ops          []jsonOp      `json:"ops,omitempty"`
	Requests     []jsonRequest `json:"requests,omitempty"`
}

// EncodeSnapshot is the gooey.serve.v1.Snapshot of n, the tree of s at
// revision rev, with the capability requests that wait for an answer.
func EncodeSnapshot(s serve.Surface, n *serve.Node, rev int64, waiting []serve.CapabilityRequest) ([]byte, error) {
	out := jsonSnapshot{
		Surface:  jsonSurface{ID: s.ID, Kind: string(s.Kind), Version: s.Version},
		Revision: rev, Requests: requests(waiting),
	}
	if n != nil {
		at := node(n)
		out.Node = &at
	}
	return json.Marshal(out)
}

// EncodeDiff is the gooey.serve.v1.Diff that takes the tree of a surface
// from one revision to another.
func EncodeDiff(surfaceID string, from, to int64, ops []serve.Op, made []serve.CapabilityRequest) ([]byte, error) {
	out := jsonDiff{SurfaceID: surfaceID, FromRevision: from, ToRevision: to, Requests: requests(made)}
	for _, o := range ops {
		at := jsonOp{Op: opKinds[o.Op], ID: o.ID, Parent: o.Parent, Index: o.Index}
		if o.Node != nil {
			n := node(o.Node)
			at.Node = &n
		}
		if o.Op == serve.OpUpdate {
			at.Fields = fields(o.Fields)
		}
		out.Ops = append(out.Ops, at)
	}
	return json.Marshal(out)
}

var opKinds = map[string]string{
	serve.OpInsert: "OP_KIND_INSERT",
	serve.OpRemove: "OP_KIND_REMOVE",
	serve.OpMove:   "OP_KIND_MOVE",
	serve.OpUpdate: "OP_KIND_UPDATE",
}

func node(n *serve.Node) jsonNode {
	out := jsonNode{
		ID: n.ID, Role: string(n.Role), Name: n.Name, Value: value(n.Value),
		States: jsonStates(n.States), Hints: hints(n.Hints), Actions: actions(n.Actions), Style: n.Style,
	}
	for _, c := range n.Children {
		out.Children = append(out.Children, node(c))
	}
	return out
}

func actions(as []serve.Action) []jsonAction {
	var out []jsonAction
	for _, a := range as {
		out = append(out, jsonAction(a))
	}
	return out
}

func hints(h map[string]any) map[string]typed {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]typed, len(h))
	for k, v := range h {
		if tv := value(v); tv != nil {
			out[k] = tv
		}
	}
	return out
}

func requests(rs []serve.CapabilityRequest) []jsonRequest {
	var out []jsonRequest
	for _, r := range rs {
		out = append(out, jsonRequest(r))
	}
	return out
}

// value is a scalar as its TypedValue case and anything else as any_json,
// whose bytes the mapping writes in base64. A value that does not marshal
// is left out, as gooey.Semantics says.
func value(v any) typed {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return typed{"stringValue": x}
	case int:
		return typed{"intValue": strconv.Itoa(x)}
	case int64:
		return typed{"intValue": strconv.FormatInt(x, 10)}
	case bool:
		return typed{"boolValue": x}
	case float64:
		switch {
		case math.IsNaN(x):
			return typed{"floatValue": "NaN"}
		case math.IsInf(x, 1):
			return typed{"floatValue": "Infinity"}
		case math.IsInf(x, -1):
			return typed{"floatValue": "-Infinity"}
		}
		return typed{"floatValue": x}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return typed{"anyJson": b}
}

// fields is an update's NodeFields. A field that is present replaces that
// field whole, so an empty one is written and not left out: {} for a value
// that is cleared.
func fields(f map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(f)) {
		switch x := f[k].(type) {
		case gooey.States:
			out[k] = jsonStates(x)
		case []serve.Action:
			out[k] = map[string]any{"actions": append([]jsonAction{}, actions(x)...)}
		default:
			switch k {
			case "hints":
				h, _ := x.(map[string]any)
				vals := hints(h)
				if vals == nil {
					vals = map[string]typed{}
				}
				out[k] = map[string]any{"values": vals}
			case "value":
				v := value(x)
				if v == nil {
					v = typed{}
				}
				out[k] = v
			default: // name and style, which are strings
				out[k] = x
			}
		}
	}
	return out
}

// jsonAct is a gooey.serve.v1.Act. The oneof's cases are pointers, so that
// "" is told from absent.
type jsonAct struct {
	SurfaceID        string  `json:"surfaceId"`
	RevisionSeen     int64   `json:"revisionSeen,string"`
	NodeID           string  `json:"nodeId"`
	Invoke           string  `json:"invoke"`
	SetValue         *string `json:"setValue"`
	CapabilityResult *struct {
		RequestID string `json:"requestId"`
		Value     string `json:"value"`
	} `json:"capabilityResult"`
	Dismissed *struct{} `json:"dismissed"`
}

// DecodeAct reads a gooey.serve.v1.Act.
func DecodeAct(b []byte) (serve.Act, error) {
	var in jsonAct
	if err := json.Unmarshal(b, &in); err != nil {
		return serve.Act{}, fmt.Errorf("browser: an act that is no Act: %w", err)
	}
	a := serve.Act{
		SurfaceID: in.SurfaceID, RevisionSeen: in.RevisionSeen, NodeID: in.NodeID,
		Invoke: in.Invoke, SetValue: in.SetValue, Dismissed: in.Dismissed != nil,
	}
	if in.CapabilityResult != nil {
		a.CapabilityResult = &serve.CapabilityResult{RequestID: in.CapabilityResult.RequestID, Value: in.CapabilityResult.Value}
	}
	if a.Invoke == "" && a.SetValue == nil && a.CapabilityResult == nil && !a.Dismissed {
		return a, errors.New("browser: an act needs one of invoke, setValue, capabilityResult and dismissed")
	}
	return a, nil
}

// decodeHello reads a gooey.serve.v1.Hello.
func decodeHello(b []byte) (serve.Hello, error) {
	var in struct {
		Client         string   `json:"client"`
		RoleSetVersion int      `json:"roleSetVersion"`
		Capabilities   []string `json:"capabilities"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return serve.Hello{}, fmt.Errorf("browser: a hello that is no Hello: %w", err)
	}
	return serve.Hello{Client: in.Client, RoleSetVersion: in.RoleSetVersion, Capabilities: in.Capabilities}, nil
}
