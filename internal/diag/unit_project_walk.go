package diag

import (
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// The projector's walk over maps and structs (unit_project.go).

func (p *projector) mapping(v reflect.Value, depth int) any {
	keys := make([]string, 0, min(v.Len(), maxFieldNodes))
	byKey := make(map[string]reflect.Value, cap(keys))
	iter := v.MapRange()
	for iter.Next() && len(keys) < maxFieldNodes {
		k := mapKey(iter.Key())
		keys = append(keys, k)
		byKey[k] = iter.Value()
	}
	sort.Strings(keys)
	tree := make(map[string]any, len(keys))
	for _, k := range keys {
		if hiddenFieldKey(k) {
			tree[k] = redactedValue
			continue
		}
		item := p.value(byKey[k], depth+1)
		tree[k] = item
		if item == truncatedValue {
			break
		}
	}
	if v.Len() > len(keys) {
		tree["<more>"] = strconv.Itoa(v.Len()-len(keys)) + " more"
	}
	return tree
}

func mapKey(k reflect.Value) string {
	if k.Kind() == reflect.String {
		return preCut(k.String(), maxKeyBytes)
	}
	if text, ok := methodText(k); ok {
		return preCut(text, maxKeyBytes)
	}
	switch k.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(k.Uint(), 10)
	}
	return unrenderableValue
}

// fields walks a struct's exported fields under their JSON names, flattening
// an untagged embedded struct as encoding/json does.
func (p *projector) fields(v reflect.Value, depth int, tree map[string]any) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, skip := jsonName(f)
		if skip {
			continue
		}
		fv := v.Field(i)
		if f.Anonymous && name == "" {
			inner := fv
			for inner.Kind() == reflect.Pointer && !inner.IsNil() {
				inner = inner.Elem()
			}
			if inner.Kind() == reflect.Struct {
				p.fields(inner, depth, tree)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if hiddenFieldKey(name) {
			tree[name] = redactedValue
			continue
		}
		item := p.value(fv, depth+1)
		tree[name] = item
		if item == truncatedValue {
			return
		}
	}
}

func jsonName(f reflect.StructField) (name string, skip bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", true
	}
	name, _, _ = strings.Cut(tag, ",")
	return name, false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
