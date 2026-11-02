package bridge

import (
	"encoding"
	"encoding/json"
	"reflect"
)

// OutboundWire returns the shell's (kind, payload) pair, the only encoder for
// page-bound replies and events. The shell adds kind to its own outer string
// envelope; payload is therefore deliberately the bridge fields only, not an
// Envelope containing a second kind field. The page types come from the
// generated TypeScript wire layer (tools/wiregen), so before encoding every
// nil slice and nil map in inner is rewritten to an empty one: the page never
// sees null where the generated type says array or record. The caller's value
// is never mutated.
func OutboundWire(kind Kind, schema, correlationID string, inner any) (string, any) {
	inner = NormalizeWire(inner)
	if inner == nil {
		inner = struct{}{}
	}
	return string(kind), outboundPayload{
		SchemaVersion: schema,
		CorrelationID: correlationID,
		Inner:         inner,
	}
}

// NormalizeWire returns a copy of v in which nil slices and nil maps are empty.
// Types with their own JSON/text encoding (time.Time, json.RawMessage, ...) are
// left alone, as are structs that embed an unexported struct (their promoted
// fields cannot be copied through reflection); both still encode correctly,
// they just keep whatever nil collections they hold.
func NormalizeWire(v any) any {
	if v == nil {
		return nil
	}
	return normalizeValue(reflect.ValueOf(v)).Interface()
}

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

func selfEncoding(t reflect.Type) bool {
	for _, m := range []reflect.Type{jsonMarshalerType, textMarshalerType} {
		if t.Implements(m) || reflect.PointerTo(t).Implements(m) {
			return true
		}
	}
	return false
}

func normalizeValue(v reflect.Value) reflect.Value {
	if !v.IsValid() {
		return v
	}
	t := v.Type()
	if t.Kind() != reflect.Interface && selfEncoding(t) {
		return v
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		out := reflect.New(t.Elem())
		out.Elem().Set(normalizeValue(v.Elem()))
		return out
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		return normalizeValue(v.Elem())
	case reflect.Struct:
		out := reflect.New(t).Elem()
		for i := 0; i < t.NumField(); i++ {
			if t.Field(i).PkgPath != "" {
				if t.Field(i).Anonymous && t.Field(i).Type.Kind() == reflect.Struct {
					return v
				}
				continue
			}
			out.Field(i).Set(normalizeValue(v.Field(i)))
		}
		return out
	case reflect.Slice:
		if v.IsNil() {
			return reflect.MakeSlice(t, 0, 0)
		}
		if t.Elem().Kind() == reflect.Uint8 {
			return v
		}
		out := reflect.MakeSlice(t, v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(normalizeValue(v.Index(i)))
		}
		return out
	case reflect.Array:
		out := reflect.New(t).Elem()
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(normalizeValue(v.Index(i)))
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return reflect.MakeMap(t)
		}
		out := reflect.MakeMapWithSize(t, v.Len())
		for _, k := range v.MapKeys() {
			out.SetMapIndex(k, normalizeValue(v.MapIndex(k)))
		}
		return out
	}
	return v
}
