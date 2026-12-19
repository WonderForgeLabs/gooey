package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/serve"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	controlv1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/control/v1"
	servev1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/serve/v1"
)

// ErrSurfaceNotFound is what a resolve function returns for a surface
// id the host does not store. The server answers NOT_FOUND.
var ErrSurfaceNotFound = errors.New("grpc: no such surface")

// maxServeHistory is how many acts' diffs a surface's session keeps for
// Get. A client further behind gets a snapshot.
const maxServeHistory = 64

// NewServeServer returns the gooey.serve.v1 server over a host's store.
//
// resolve returns the stored surface for an id and the Config of its
// session. It runs on every Open, so a client never sends markup or
// values (docs/specs/2026-12-19-serve-contract.md). Return
// ErrSurfaceNotFound for an unknown id; a gRPC status error is passed
// through; any other error is INTERNAL with no detail on the wire.
//
// The server keeps one session per surface id: Open starts it from the
// stored surface and replaces a live one, Dismissed ends it. A server
// restart ends every session, and an Act or Get on a surface that is not
// open is FAILED_PRECONDITION, which tells the client to Open again.
//
// The returned value also has a Close method, `interface{ Close() }`,
// that ends every session.
func NewServeServer(resolve func(ctx context.Context, surfaceID string) (serve.Surface, serve.Config, error)) servev1.ServeServer {
	return &serveServer{resolve: resolve, live: map[string]*serveEntry{}}
}

type serveServer struct {
	servev1.UnimplementedServeServer
	resolve func(ctx context.Context, surfaceID string) (serve.Surface, serve.Config, error)

	mu   sync.Mutex
	live map[string]*serveEntry
}

// serveEntry is one open surface: its session and the diffs of its
// recent acts. mu orders acts, so the history is in revision order.
type serveEntry struct {
	mu       sync.Mutex
	sess     *serve.Session
	surface  *servev1.Surface
	history  []*servev1.Diff
	answered map[string]bool
}

// Close ends every session.
func (s *serveServer) Close() {
	s.mu.Lock()
	live := s.live
	s.live = map[string]*serveEntry{}
	s.mu.Unlock()
	for _, e := range live {
		e.sess.Close()
	}
}

func (s *serveServer) Open(ctx context.Context, req *servev1.OpenRequest) (*servev1.Snapshot, error) {
	h := req.GetHello()
	if req.GetSurfaceId() == "" || h == nil {
		return nil, status.Error(codes.InvalidArgument, "an open request needs a surface_id and a hello")
	}
	if int(h.RoleSetVersion) < serve.RoleSetVersion {
		return nil, status.Errorf(codes.FailedPrecondition,
			"client %q draws role set v%d; this server needs role set v%d", h.Client, h.RoleSetVersion, serve.RoleSetVersion)
	}
	surf, cfg, err := s.resolve(ctx, req.SurfaceId)
	if err != nil {
		if errors.Is(err, ErrSurfaceNotFound) {
			return nil, status.Errorf(codes.NotFound, "no surface %q", req.SurfaceId)
		}
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, status.Error(codes.Internal, "the surface could not be loaded")
	}
	if surf.ID == "" {
		surf.ID = req.SurfaceId
	}
	if surf.ID != req.SurfaceId {
		return nil, status.Error(codes.Internal, "the surface could not be loaded")
	}
	sess, err := serve.Open(surf, serve.Hello{Client: h.Client, RoleSetVersion: int(h.RoleSetVersion), Capabilities: h.Capabilities}, cfg)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	tree, rev := sess.Snapshot()
	e := &serveEntry{
		sess:     sess,
		surface:  &servev1.Surface{Id: surf.ID, Kind: string(surf.Kind), Version: surf.Version, Revision: surf.Revision},
		answered: map[string]bool{},
	}
	s.mu.Lock()
	old := s.live[surf.ID]
	s.live[surf.ID] = e
	s.mu.Unlock()
	if old != nil {
		old.sess.Close()
	}
	return e.snapshot(tree, rev), nil
}

func (s *serveServer) Get(_ context.Context, req *servev1.GetRequest) (*servev1.GetResponse, error) {
	e, err := s.entry(req.GetSurfaceId())
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	tree, rev := e.sess.Snapshot()
	if tree == nil {
		return nil, s.closed(req.SurfaceId, e)
	}
	if req.SinceRevision != nil {
		if d, ok := e.since(req.GetSurfaceId(), *req.SinceRevision, rev); ok {
			return &servev1.GetResponse{Result: &servev1.GetResponse_Diff{Diff: d}}, nil
		}
	}
	return &servev1.GetResponse{Result: &servev1.GetResponse_Snapshot{Snapshot: e.snapshot(tree, rev)}}, nil
}

func (s *serveServer) Act(_ context.Context, req *servev1.Act) (*servev1.ActResponse, error) {
	a, err := actFromProto(req)
	if err != nil {
		return nil, err
	}
	e, err := s.entry(req.SurfaceId)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	res, err := e.sess.Apply(a)
	switch {
	case errors.Is(err, serve.ErrStale):
		return &servev1.ActResponse{Result: &servev1.ActResponse_StaleSnapshot{StaleSnapshot: e.snapshot(res.Snapshot, res.Revision)}}, nil
	case errors.Is(err, serve.ErrClosed):
		return nil, s.closed(req.SurfaceId, e)
	case errors.Is(err, serve.ErrUnknownRequest):
		return nil, status.Error(codes.NotFound, err.Error())
	}
	// The act ran even when the host's command failed, so its diff is
	// kept for Get before the error is answered.
	d := e.record(req.SurfaceId, res)
	if a.CapabilityResult != nil {
		e.answered[a.CapabilityResult.RequestID] = true
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "the act failed")
	}
	if a.Dismissed {
		s.end(req.SurfaceId, e)
	}
	return &servev1.ActResponse{Result: &servev1.ActResponse_Diff{Diff: d}}, nil
}

func (s *serveServer) entry(id string) (*serveEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.live[id]
	if e == nil {
		return nil, status.Errorf(codes.FailedPrecondition, "surface %q is not open; call Open first", id)
	}
	return e, nil
}

// end drops e as the live session of id, if it still is, and closes it.
func (s *serveServer) end(id string, e *serveEntry) {
	s.mu.Lock()
	if s.live[id] == e {
		delete(s.live, id)
	}
	s.mu.Unlock()
	e.sess.Close()
}

func (s *serveServer) closed(id string, e *serveEntry) error {
	s.end(id, e)
	return status.Errorf(codes.FailedPrecondition, "the session of surface %q is closed; call Open again", id)
}

func (e *serveEntry) snapshot(n *serve.Node, rev int64) *servev1.Snapshot {
	return &servev1.Snapshot{Surface: e.surface, Node: nodeToServeProto(n), Revision: rev}
}

// record turns an act's Result into the Diff the act answers with, and
// keeps it when the revision moved.
func (e *serveEntry) record(id string, res serve.Result) *servev1.Diff {
	d := &servev1.Diff{SurfaceId: id, FromRevision: res.Revision, ToRevision: res.Revision}
	if len(res.Ops) == 0 && len(res.Requests) == 0 {
		return d
	}
	// A revision moves on by one for an act that changes something.
	d.FromRevision = res.Revision - 1
	for _, o := range res.Ops {
		d.Ops = append(d.Ops, opToServeProto(o))
	}
	for _, r := range res.Requests {
		d.Requests = append(d.Requests, &servev1.CapabilityRequest{
			RequestId: r.RequestID, Capability: r.Capability, Fn: r.Fn, NodeId: r.NodeID, Args: r.Args,
		})
	}
	e.history = append(e.history, d)
	if len(e.history) > maxServeHistory {
		e.history = e.history[len(e.history)-maxServeHistory:]
		e.pruneAnswered()
	}
	return d
}

// pruneAnswered forgets the answered requests that no kept diff lists.
func (e *serveEntry) pruneAnswered() {
	kept := map[string]bool{}
	for _, d := range e.history {
		for _, r := range d.Requests {
			if e.answered[r.RequestId] {
				kept[r.RequestId] = true
			}
		}
	}
	e.answered = kept
}

// since returns the diff from revision from to the current revision cur,
// when the history holds every step between them.
func (e *serveEntry) since(id string, from, cur int64) (*servev1.Diff, bool) {
	if from == cur {
		return &servev1.Diff{SurfaceId: id, FromRevision: cur, ToRevision: cur}, true
	}
	i := -1
	for j, d := range e.history {
		if d.FromRevision == from {
			i = j
			break
		}
	}
	if i < 0 {
		return nil, false
	}
	steps := e.history[i:]
	for j := 1; j < len(steps); j++ {
		if steps[j].FromRevision != steps[j-1].ToRevision {
			return nil, false
		}
	}
	if steps[len(steps)-1].ToRevision != cur {
		return nil, false
	}
	if len(steps) == 1 && len(e.answered) == 0 {
		return steps[0], true
	}
	out := &servev1.Diff{SurfaceId: id, FromRevision: from, ToRevision: cur}
	for _, d := range steps {
		out.Ops = append(out.Ops, d.Ops...)
		for _, r := range d.Requests {
			if !e.answered[r.RequestId] {
				out.Requests = append(out.Requests, r)
			}
		}
	}
	return out, true
}

// actFromProto reads the oneof of an Act into serve's Act.
func actFromProto(req *servev1.Act) (serve.Act, error) {
	a := serve.Act{SurfaceID: req.GetSurfaceId(), RevisionSeen: req.GetRevisionSeen(), NodeID: req.GetNodeId()}
	switch v := req.GetAction().(type) {
	case *servev1.Act_Invoke:
		a.Invoke = v.Invoke
	case *servev1.Act_SetValue:
		s := v.SetValue
		a.SetValue = &s
	case *servev1.Act_CapabilityResult:
		if v.CapabilityResult == nil {
			return a, status.Error(codes.InvalidArgument, "the capability_result is empty")
		}
		a.CapabilityResult = &serve.CapabilityResult{RequestID: v.CapabilityResult.RequestId, Value: v.CapabilityResult.Value}
	case *servev1.Act_Dismissed:
		a.Dismissed = true
	}
	if req.GetSurfaceId() == "" {
		return a, status.Error(codes.InvalidArgument, "an act needs a surface_id")
	}
	if a.Invoke == "" && a.SetValue == nil && a.CapabilityResult == nil && !a.Dismissed {
		return a, status.Error(codes.InvalidArgument, "an act needs exactly one of invoke, set_value, capability_result and dismissed")
	}
	return a, nil
}

// ---- conversions ----

func nodeToServeProto(n *serve.Node) *servev1.Node {
	if n == nil {
		return nil
	}
	out := &servev1.Node{
		Id: n.ID, Role: string(n.Role), Name: n.Name,
		Value:   serveValueToProto(n.Value),
		States:  statesToServeProto(n.States),
		Hints:   hintsToServeProto(n.Hints),
		Actions: actionsToServeProto(n.Actions),
		Style:   n.Style,
	}
	for _, c := range n.Children {
		out.Children = append(out.Children, nodeToServeProto(c))
	}
	return out
}

func statesToServeProto(s gooey.States) *servev1.States {
	return &servev1.States{Disabled: s.Disabled, Checked: s.Checked, Selected: s.Selected, Busy: s.Busy, Invalid: s.Invalid}
}

func actionsToServeProto(as []serve.Action) []*servev1.Action {
	var out []*servev1.Action
	for _, a := range as {
		out = append(out, &servev1.Action{Kind: a.Kind, Name: a.Name})
	}
	return out
}

func hintsToServeProto(h map[string]any) map[string]*controlv1.TypedValue {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]*controlv1.TypedValue, len(h))
	for k, v := range h {
		if tv := serveValueToProto(v); tv != nil {
			out[k] = tv
		}
	}
	return out
}

// serveValueToProto carries a node value or hint: a scalar as its
// TypedValue case, anything else as any_json. A value that does not
// marshal is dropped, as semantic.go documents for Semantics.Value.
func serveValueToProto(v any) *controlv1.TypedValue {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_StringValue{StringValue: x}}
	case int:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_IntValue{IntValue: int64(x)}}
	case int64:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_IntValue{IntValue: x}}
	case bool:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_BoolValue{BoolValue: x}}
	case float64:
		return &controlv1.TypedValue{Kind: &controlv1.TypedValue_FloatValue{FloatValue: x}}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return &controlv1.TypedValue{Kind: &controlv1.TypedValue_AnyJson{AnyJson: b}}
}

func opToServeProto(o serve.Op) *servev1.Op {
	out := &servev1.Op{Id: o.ID, Parent: o.Parent, Index: int32(o.Index), Node: nodeToServeProto(o.Node)}
	switch o.Op {
	case serve.OpInsert:
		out.Op = servev1.OpKind_OP_KIND_INSERT
	case serve.OpRemove:
		out.Op = servev1.OpKind_OP_KIND_REMOVE
	case serve.OpMove:
		out.Op = servev1.OpKind_OP_KIND_MOVE
	case serve.OpUpdate:
		out.Op = servev1.OpKind_OP_KIND_UPDATE
		out.Fields = fieldsToServeProto(o.Fields)
	}
	return out
}

// fieldsToServeProto reads an update op's Fields: only the keys present
// are set, each replacing its field whole.
func fieldsToServeProto(f map[string]any) *servev1.NodeFields {
	out := &servev1.NodeFields{}
	for k, v := range f {
		switch k {
		case "name":
			s, _ := v.(string)
			out.Name = &s
		case "value":
			out.Value = serveValueToProto(v)
			if out.Value == nil {
				out.Value = &controlv1.TypedValue{}
			}
		case "states":
			s, _ := v.(gooey.States)
			out.States = statesToServeProto(s)
		case "hints":
			h, _ := v.(map[string]any)
			out.Hints = &servev1.HintSet{Values: hintsToServeProto(h)}
		case "actions":
			a, _ := v.([]serve.Action)
			out.Actions = &servev1.ActionSet{Actions: actionsToServeProto(a)}
		case "style":
			s, _ := v.(string)
			out.Style = &s
		}
	}
	return out
}
