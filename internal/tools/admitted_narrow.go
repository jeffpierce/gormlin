package tools

import (
	"encoding/json"
)

// FilterDefinitions returns the definitions a provider may advertise for the
// set: a family with no admitted action is dropped, and each remaining
// family's action enum is narrowed to the admitted actions. A nil set returns
// the definitions unchanged. Input is not modified.
func (a *AdmittedTools) FilterDefinitions(defs []ToolDefinition) ([]ToolDefinition, error) {
	if a == nil || a.all {
		return defs, nil
	}
	out := make([]ToolDefinition, 0, len(defs))
	for _, def := range defs {
		narrowed, keep, err := a.narrow(def)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, narrowed)
		}
	}
	return out, nil
}

func (a *AdmittedTools) narrow(def ToolDefinition) (ToolDefinition, bool, error) {
	granted := false
	for _, pair := range definitionActionPairs(def) {
		if a.Allows(pair.Family, pair.Action) {
			granted = true
		}
	}
	if !granted {
		return def, false, nil
	}
	var schema map[string]json.RawMessage
	if err := json.Unmarshal(def.InputSchema, &schema); err != nil || schema == nil {
		return def, false, schemaError(def.Name)
	}
	var props map[string]json.RawMessage
	if raw, ok := schema["properties"]; ok {
		if err := json.Unmarshal(raw, &props); err != nil {
			return def, false, schemaError(def.Name)
		}
	}
	if def.Name == "palace" {
		if err := a.narrowPalace(props); err != nil {
			return def, false, err
		}
	} else if err := a.narrowActionEnum(def.Name, props); err != nil {
		return def, false, err
	}
	if props != nil {
		schema["properties"], _ = json.Marshal(props)
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return def, false, err
	}
	def.InputSchema = raw
	return def, true, nil
}

// narrowActionEnum rewrites props["action"].enum to the admitted actions of
// family. A schema with no action enum has nothing to narrow.
func (a *AdmittedTools) narrowActionEnum(family string, props map[string]json.RawMessage) error {
	raw, ok := props["action"]
	if !ok {
		return nil
	}
	var node map[string]json.RawMessage
	if err := json.Unmarshal(raw, &node); err != nil {
		return schemaError(family)
	}
	var enum []string
	if json.Unmarshal(node["enum"], &enum) != nil || len(enum) == 0 {
		return nil
	}
	kept := make([]string, 0, len(enum))
	for _, action := range enum {
		if a.Allows(family, action) {
			kept = append(kept, action)
		}
	}
	node["enum"], _ = json.Marshal(kept)
	props["action"], _ = json.Marshal(node)
	return nil
}

// narrowPalace drops the areas with no admitted action and narrows each
// remaining area's request schema. The area enum and request branches are
// parallel by index (see tools/palace.definition).
func (a *AdmittedTools) narrowPalace(props map[string]json.RawMessage) error {
	var areaNode map[string]json.RawMessage
	var areas []string
	if json.Unmarshal(props["area"], &areaNode) != nil || json.Unmarshal(areaNode["enum"], &areas) != nil {
		return schemaError("palace")
	}
	var request map[string]json.RawMessage
	if json.Unmarshal(props["request"], &request) != nil {
		return schemaError("palace")
	}
	var branches []json.RawMessage
	_, multi := request["anyOf"]
	if multi {
		if json.Unmarshal(request["anyOf"], &branches) != nil || len(branches) != len(areas) {
			return schemaError("palace")
		}
	} else {
		branches = []json.RawMessage{props["request"]}
	}
	keptAreas := []string{}
	keptBranches := []json.RawMessage{}
	for i, area := range areas {
		var branch, branchProps map[string]json.RawMessage
		if json.Unmarshal(branches[i], &branch) != nil || json.Unmarshal(branch["properties"], &branchProps) != nil {
			return schemaError("palace")
		}
		family := "palace_" + area
		if !a.grantsAnyAction(family, branchProps) {
			continue
		}
		if err := a.narrowActionEnum(family, branchProps); err != nil {
			return err
		}
		branch["properties"], _ = json.Marshal(branchProps)
		rawBranch, _ := json.Marshal(branch)
		keptAreas = append(keptAreas, area)
		keptBranches = append(keptBranches, rawBranch)
	}
	areaNode["enum"], _ = json.Marshal(keptAreas)
	props["area"], _ = json.Marshal(areaNode)
	if multi {
		request["anyOf"], _ = json.Marshal(keptBranches)
		props["request"], _ = json.Marshal(request)
	} else {
		props["request"] = keptBranches[0]
	}
	return nil
}

func (a *AdmittedTools) grantsAnyAction(family string, props map[string]json.RawMessage) bool {
	var node struct {
		Enum []string `json:"enum"`
	}
	_ = json.Unmarshal(props["action"], &node)
	for _, action := range node.Enum {
		if a.Allows(family, action) {
			return true
		}
	}
	return false
}

type schemaError string

func (e schemaError) Error() string {
	return "tool " + string(e) + " has a schema the role filter cannot narrow"
}
