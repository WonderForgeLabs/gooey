package serve

import (
	"fmt"

	"github.com/WonderForgeLabs/gooey/prop"
)

// SetValues changes the surface's values from the host's side, such as a
// status page's readings, and returns what it did to the tree: the diff a
// client is sent, as an act's Result is.
//
// vals holds the values that change, by the names the surface was opened
// with; the others stay as they are, and so does what a person typed into
// them. A name the surface does not have, or a value of another type than
// the one it was opened with, is an error, and then nothing is set.
//
// All of vals lands in one step: no client sees some of it without the
// rest. The revision moves on by one when the tree changed, and stays when
// it did not. It runs no command, not even the Changed or SelectionChanged
// of an input whose value it sets, because no person did anything.
//
// It is safe from any goroutine, Config.OnCommand's included.
func (s *Session) SetValues(vals map[string]any) (Result, error) {
	var res Result
	var err error
	if rerr := s.run(func() { res, err = s.setValues(vals) }); rerr != nil {
		return Result{}, rerr
	}
	return res, err
}

func (s *Session) setValues(vals map[string]any) (Result, error) {
	sets := make([]func(), 0, len(vals))
	for k, v := range vals {
		set, err := s.setter(k, v)
		if err != nil {
			return Result{Revision: s.rev}, err
		}
		if set != nil {
			sets = append(sets, set)
		}
	}
	for _, set := range sets {
		set()
	}
	s.settle()
	return s.commit(), nil
}

// setter returns what gives the value k of the surface v, or nil when it
// holds v already.
func (s *Session) setter(k string, v any) (func(), error) {
	switch h := s.handles[k].(type) {
	case nil:
		return nil, fmt.Errorf("serve: the surface has no value %q", k)
	case *prop.Property[string]:
		return scalar(h, k, v)
	case *prop.Property[int]:
		return scalar(h, k, v)
	case *prop.Property[int64]:
		return scalar(h, k, v)
	case *prop.Property[bool]:
		return scalar(h, k, v)
	case *prop.Property[float64]:
		return scalar(h, k, v)
	case *prop.Property[[]map[string]any]:
		rows, ok := v.([]map[string]any)
		if !ok {
			return nil, typeError(k, v, h.Get())
		}
		// The rows are the caller's to change after the call. Diff compares
		// the trees, so rows that say the same cost no revision.
		rows = copyRecords(rows)
		return func() { h.Set(rows) }, nil
	default:
		return nil, fmt.Errorf("serve: value %q is held as %T", k, h)
	}
}

func scalar[T comparable](h *prop.Property[T], k string, v any) (func(), error) {
	x, ok := v.(T)
	if !ok {
		return nil, typeError(k, v, h.Get())
	}
	if h.Get() == x {
		return nil, nil
	}
	return func() { h.Set(x) }, nil
}

func typeError(k string, got, held any) error {
	return fmt.Errorf("serve: value %q is %T; the surface was opened with %T", k, got, held)
}
