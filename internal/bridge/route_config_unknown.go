package bridge

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
)

var jsonUnmarshaler = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

// unknownJSONFields names the object keys in payload that encoding/json would
// drop when decoding into a value of type t (matched case-insensitively, as
// encoding/json matches). Nested objects are followed for struct fields, so a
// stale key inside patch.general comes back as "patch.general.<key>". Slices
// and maps are not descended into, nor is a type with its own UnmarshalJSON
// (its keys are its own business). The apply command is still decoded
// leniently; this only lets the route say what it ignored.
func unknownJSONFields(payload []byte, t reflect.Type) []string {
	var out []string
	collectUnknownJSON(payload, t, "", &out)
	sort.Strings(out)
	return out
}

func collectUnknownJSON(payload []byte, t reflect.Type, prefix string, out *[]string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || reflect.PointerTo(t).Implements(jsonUnmarshaler) {
		return
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(payload, &object) != nil {
		return
	}
	fields := jsonFieldTypes(t)
	for key, raw := range object {
		field, ok := fields[strings.ToLower(key)]
		if !ok {
			*out = append(*out, prefix+key)
			continue
		}
		collectUnknownJSON(raw, field, prefix+key+".", out)
	}
}

// jsonFieldTypes maps each lowercased JSON name encoding/json decodes for t
// to its field type, promoting untagged embedded structs as encoding/json does.
// Fields tagged "-" are absent: the decoder drops them too.
func jsonFieldTypes(t reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if tag == "-" {
			continue
		}
		if f.Anonymous && name == "" {
			embedded := f.Type
			for embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct {
				for k, v := range jsonFieldTypes(embedded) {
					if _, taken := fields[k]; !taken {
						fields[k] = v
					}
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		fields[strings.ToLower(name)] = f.Type
	}
	return fields
}
