package main

import (
	"go/token"
	"go/types"
	"testing"
)

// Go 1.27 made encoding/json.RawMessage an alias of encoding/json/jsontext.Value
// (go doc encoding/json.RawMessage on go1.27.4: "type RawMessage = jsontext.Value").
// expr unaliases first, so it is handed a jsontext.Value, a named type with its
// own MarshalJSON. That must still map to unknown, or every json.RawMessage
// field on the wire fails generation ("type Value has a custom MarshalJSON"),
// which broke `npm run build` for anyone on the current Homebrew Go.
//
// The types are built by hand so this test fails on the old mapper under any
// toolchain, not only on 1.27+.
func TestRawMessageAliasOfJSONTextValueMapsToUnknown(t *testing.T) {
	bytes := types.NewSlice(types.Typ[types.Byte])

	jsontext := types.NewPackage("encoding/json/jsontext", "jsontext")
	value := types.NewNamed(types.NewTypeName(token.NoPos, jsontext, "Value", nil), bytes, nil)
	results := types.NewTuple(
		types.NewVar(token.NoPos, nil, "", bytes),
		types.NewVar(token.NoPos, nil, "", types.Universe.Lookup("error").Type()),
	)
	recv := types.NewVar(token.NoPos, jsontext, "v", value)
	value.AddMethod(types.NewFunc(token.NoPos, jsontext, "MarshalJSON", types.NewSignatureType(recv, nil, nil, nil, results, false)))

	jsonPkg := types.NewPackage("encoding/json", "json")
	rawMessage := types.NewAlias(types.NewTypeName(token.NoPos, jsonPkg, "RawMessage", nil), value)

	for name, typ := range map[string]types.Type{
		"json.RawMessage as an alias of jsontext.Value": rawMessage,
		"jsontext.Value used directly":                  value,
	} {
		got, err := newMapper(nil).expr(typ, "Msg.raw")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got != "unknown" {
			t.Errorf("%s: mapped to %q, want unknown", name, got)
		}
	}
}
