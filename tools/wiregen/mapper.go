package main

import (
	"fmt"
	"go/constant"
	"go/types"
	"sort"
	"strings"
)

// mapper turns Go types into TypeScript expressions and collects the named
// types they reference so each is emitted exactly once.
type mapper struct {
	queue  []*types.TypeName
	queued map[string]*types.TypeName
	decls  map[string]string
	enums  map[string][]string
	open   map[string]bool
	// unions and extra carry Surface.Unions: the field overrides and the
	// alias declarations they produce.
	unions map[string]Union
	extra  map[string]string
}

func newMapper(open []string) *mapper {
	set := map[string]bool{}
	for _, o := range open {
		set[o] = true
	}
	return &mapper{queued: map[string]*types.TypeName{}, decls: map[string]string{}, enums: map[string][]string{}, open: set, unions: map[string]Union{}, extra: map[string]string{}}
}

func (m *mapper) enqueue(tn *types.TypeName, where string) error {
	if prev, ok := m.queued[tn.Name()]; ok {
		if prev != tn {
			return fmt.Errorf("wiregen: %s: type name %s is defined in both %s and %s", where, tn.Name(), prev.Pkg().Path(), tn.Pkg().Path())
		}
		return nil
	}
	m.queued[tn.Name()] = tn
	m.queue = append(m.queue, tn)
	return nil
}

func hasMarshaler(t types.Type) string {
	for _, name := range []string{"MarshalJSON", "MarshalText"} {
		for _, recv := range []types.Type{t, types.NewPointer(t)} {
			if obj, _, _ := types.LookupFieldOrMethod(recv, true, nil, name); obj != nil {
				if _, ok := obj.(*types.Func); ok {
					return name
				}
			}
		}
	}
	return ""
}

// expr returns the TS expression for t. where names the type and field for errors.
func (m *mapper) expr(t types.Type, where string) (string, error) {
	t = types.Unalias(t)
	if n, ok := t.(*types.Named); ok {
		obj := n.Obj()
		if obj.Pkg() != nil {
			switch obj.Pkg().Path() + "." + obj.Name() {
			case "time.Time":
				return "string", nil
			case "encoding/json.RawMessage", "encoding/json/jsontext.Value":
				// Raw JSON. Go 1.27 made json.RawMessage an alias of
				// jsontext.Value (go doc on go1.27.4: "type RawMessage =
				// jsontext.Value"), and Unalias above resolves it, so on
				// 1.27+ the RawMessage case alone never matches and the
				// MarshalJSON check below refused every RawMessage field.
				return "unknown", nil
			case seamPkg + ".ConfigRevision":
				return "string | number | null", nil
			}
		}
		if ts, ok := wireOverrides[obj.Name()]; ok {
			return ts, nil
		}
		if mk := hasMarshaler(n); mk != "" {
			return "", fmt.Errorf("wiregen: %s: type %s has a custom %s; add an explicit mapping before using it on the wire", where, obj.Name(), mk)
		}
		switch u := n.Underlying().(type) {
		case *types.Struct:
			if err := m.enqueue(obj, where); err != nil {
				return "", err
			}
			return obj.Name(), nil
		case *types.Basic:
			if u.Kind() == types.String {
				if vals := constsOf(n); len(vals) > 0 && !m.open[obj.Name()] {
					m.enums[obj.Name()] = vals
					if err := m.enqueue(obj, where); err != nil {
						return "", err
					}
					return obj.Name(), nil
				}
			}
		}
		return m.expr(n.Underlying(), where)
	}
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.Info()&types.IsBoolean != 0:
			return "boolean", nil
		case u.Info()&types.IsString != 0:
			return "string", nil
		case u.Info()&(types.IsInteger|types.IsFloat) != 0:
			return "number", nil
		}
	case *types.Pointer:
		inner, err := m.expr(u.Elem(), where)
		if err != nil {
			return "", err
		}
		return inner + " | null", nil
	case *types.Slice:
		if b, ok := u.Elem().Underlying().(*types.Basic); ok && b.Kind() == types.Byte {
			return "string", nil
		}
		return m.list(u.Elem(), where)
	case *types.Array:
		return m.list(u.Elem(), where)
	case *types.Map:
		if k, ok := u.Key().Underlying().(*types.Basic); !ok || k.Info()&types.IsString == 0 {
			return "", fmt.Errorf("wiregen: %s: map key %s is not a string", where, u.Key())
		}
		v, err := m.expr(u.Elem(), where)
		if err != nil {
			return "", err
		}
		return "Readonly<Record<string, " + v + ">>", nil
	case *types.Interface:
		return "", fmt.Errorf("wiregen: %s: untyped payload %s is banned on migrated surfaces; use a named type", where, u)
	}
	return "", fmt.Errorf("wiregen: %s: cannot map Go type %s", where, t)
}

func (m *mapper) list(elem types.Type, where string) (string, error) {
	inner, err := m.expr(elem, where)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(inner, " <") {
		inner = "(" + inner + ")"
	}
	return "readonly " + inner + "[]", nil
}

// constsOf lists the string constants declared with the named type, in
// source order.
func constsOf(n *types.Named) []string {
	scope := n.Obj().Pkg().Scope()
	type entry struct {
		file string
		off  int
		val  string
	}
	var found []entry
	for _, name := range scope.Names() {
		c, ok := scope.Lookup(name).(*types.Const)
		if !ok || !types.Identical(c.Type(), n) || c.Val().Kind() != constant.String {
			continue
		}
		if sourceFset == nil { // sequentially parsed callers (tests): Pos order is already stable
			found = append(found, entry{"", int(c.Pos()), constant.StringVal(c.Val())})
			continue
		}
		p := sourceFset.PositionFor(c.Pos(), false)
		found = append(found, entry{p.Filename, p.Offset, constant.StringVal(c.Val())})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].file != found[j].file {
			return found[i].file < found[j].file
		}
		return found[i].off < found[j].off
	})
	out := make([]string, len(found))
	for i, e := range found {
		out[i] = e.val
	}
	return out
}
