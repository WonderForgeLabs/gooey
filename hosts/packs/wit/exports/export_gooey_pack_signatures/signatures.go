//go:build wasip1

// Package export_gooey_pack_signatures is a pack's
// gooey:pack/signatures@0.1.0 export: the types of the functions packrt
// has registered.
package export_gooey_pack_signatures

import (
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	types "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/gooey_pack_types"
)

// Signatures lists the functions whose types are given.
func Signatures() []types.Signature {
	var out []types.Signature
	for _, f := range packrt.Describe() {
		if f.Types == nil {
			continue
		}
		s := types.Signature{Name: f.Name, Parameters: make([]types.Kind, len(f.Types.Parameters)), Returns: types.Kind(f.Types.Returns)}
		for i, k := range f.Types.Parameters {
			s.Parameters[i] = types.Kind(k)
		}
		out = append(out, s)
	}
	return out
}
