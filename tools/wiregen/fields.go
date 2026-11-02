package main

import (
	"go/types"
	"reflect"
	"sort"
	"strings"
)

// jsonField is one wire field after encoding/json's naming, omission and
// embedded-struct flattening rules.
type jsonField struct {
	name     string
	typ      types.Type
	optional bool
	asString bool
	depth    int
	tagged   bool
	order    int
}

func parseTag(f *types.Var, tag string) (name string, opts map[string]bool, skip bool) {
	raw, has := reflect.StructTag(tag).Lookup("json")
	if has && raw == "-" {
		return "", nil, true
	}
	parts := strings.Split(raw, ",")
	opts = map[string]bool{}
	for _, o := range parts[1:] {
		opts[o] = true
	}
	return parts[0], opts, false
}

// flatten returns the wire fields of st exactly as encoding/json would emit
// them: embedded structs without a json name are flattened, shallower fields
// win, and an unresolved tie drops the name.
func flatten(owner string, st *types.Struct) ([]jsonField, error) {
	var all []jsonField
	seq := 0
	var walk func(owner string, st *types.Struct, depth int, optional bool, seen map[*types.Struct]bool) error
	walk = func(owner string, st *types.Struct, depth int, optional bool, seen map[*types.Struct]bool) error {
		if seen[st] {
			return nil
		}
		seen[st] = true
		defer delete(seen, st)
		for i := 0; i < st.NumFields(); i++ {
			f := st.Field(i)
			name, opts, skip := parseTag(f, st.Tag(i))
			if skip {
				continue
			}
			if f.Anonymous() && name == "" {
				t := f.Type()
				ptr := false
				if p, ok := t.(*types.Pointer); ok {
					t, ptr = p.Elem(), true
				}
				if inner, ok := t.Underlying().(*types.Struct); ok {
					if err := walk(owner+"."+f.Name(), inner, depth+1, optional || ptr, seen); err != nil {
						return err
					}
					continue
				}
			}
			if !f.Exported() {
				continue
			}
			tagged := name != ""
			if name == "" {
				name = f.Name()
			}
			seq++
			all = append(all, jsonField{name: name, typ: f.Type(), depth: depth, tagged: tagged, order: seq,
				optional: optional || opts["omitempty"] || opts["omitzero"], asString: opts["string"]})
		}
		return nil
	}
	if err := walk(owner, st, 0, false, map[*types.Struct]bool{}); err != nil {
		return nil, err
	}
	byName := map[string][]jsonField{}
	for _, f := range all {
		byName[f.name] = append(byName[f.name], f)
	}
	var out []jsonField
	for _, group := range byName {
		best := group[0].depth
		for _, f := range group {
			if f.depth < best {
				best = f.depth
			}
		}
		var top []jsonField
		for _, f := range group {
			if f.depth == best {
				top = append(top, f)
			}
		}
		if len(top) > 1 {
			var tagged []jsonField
			for _, f := range top {
				if f.tagged {
					tagged = append(tagged, f)
				}
			}
			if len(tagged) != 1 {
				continue
			}
			top = tagged
		}
		out = append(out, top[0])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].order < out[j].order })
	return out, nil
}
