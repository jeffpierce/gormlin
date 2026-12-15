//go:build windows || darwin || linux

package cef

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

type nativeAXNode struct {
	ID          string             `json:"nodeId"`
	ParentID    string             `json:"parentId,omitempty"`
	ChildIDs    []string           `json:"childIds,omitempty"`
	Role        nativeAXValue      `json:"role"`
	Name        nativeAXValue      `json:"name"`
	Description nativeAXValue      `json:"description"`
	Properties  []nativeAXProperty `json:"properties,omitempty"`
}

type nativeAXValue struct {
	Value any `json:"value"`
}

type nativeAXProperty struct {
	Name  string        `json:"name"`
	Value nativeAXValue `json:"value"`
}

func nativeAXNodes(elements []computeruse.Element) ([]nativeAXNode, error) {
	elements = addUIAAggregateRoles(elements)
	elements = addValuePatternText(elements)
	if len(elements) == 0 {
		return nil, errors.New("native accessibility provider returned no elements")
	}
	seen := make(map[string]bool, len(elements))
	children := make(map[string][]string, len(elements))
	for _, element := range elements {
		if element.ID == "" || seen[element.ID] {
			return nil, errors.New("native accessibility provider returned an empty or duplicate element id")
		}
		seen[element.ID] = true
		if element.ParentID != "" {
			children[element.ParentID] = append(children[element.ParentID], element.ID)
		}
	}
	nodes := make([]nativeAXNode, 0, len(elements))
	for _, element := range elements {
		if element.Role == "" {
			return nil, fmt.Errorf("native accessibility element %q has no platform role", element.ID)
		}
		if element.ParentID != "" && !seen[element.ParentID] {
			return nil, fmt.Errorf("native accessibility parent %q is absent", element.ParentID)
		}
		role := nativeAXRole(element)
		node := nativeAXNode{ID: element.ID, ParentID: element.ParentID, ChildIDs: children[element.ID],
			Role: nativeAXValue{Value: role}, Name: nativeAXValue{Value: elementName(element)},
			Description: nativeAXValue{Value: element.Description}}
		add := func(name string, value any) {
			node.Properties = append(node.Properties, nativeAXProperty{Name: name, Value: nativeAXValue{Value: value}})
		}
		// Only states the platform reported: invalid, modal and a column
		// header's readonly/required are not read from UIA, so they are absent
		// rather than a constant false that contradicts aria-invalid/aria-modal.
		if role == "combobox" && element.ExpandState != "" {
			add("haspopup", "menu")
		}
		if !element.Enabled {
			add("disabled", true)
		}
		if element.Focused {
			add("focused", true)
		}
		if element.Focusable != nil {
			if *element.Focusable {
				add("focusable", true)
			}
		}
		if element.Offscreen {
			add("offscreen", true)
		}
		if element.Required != nil && (role == "textbox" || ((role == "combobox" || role == "checkbox") && *element.Required)) {
			add("required", *element.Required)
		}
		if element.Multiline != nil && role == "textbox" {
			add("multiline", *element.Multiline)
		}
		if element.Level != nil {
			add("level", *element.Level)
		}
		if element.Selected != nil {
			add("selected", *element.Selected)
		}
		if element.ExpandState != "" {
			add("expanded", element.ExpandState == "expanded")
		}
		if element.ToggleState != "" {
			switch element.ToggleState {
			case "on":
				add("checked", "true")
			case "off":
				add("checked", "false")
			case "indeterminate":
				add("checked", "mixed")
			}
		}
		if element.ReadOnly != nil && (role == "textbox" || (role == "combobox" && *element.ReadOnly)) {
			add("readonly", *element.ReadOnly)
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

func addUIAAggregateRoles(elements []computeruse.Element) []computeruse.Element {
	byID, children := make(map[string]computeruse.Element, len(elements)), make(map[string][]string, len(elements))
	for _, element := range elements {
		byID[element.ID] = element
		if element.ParentID != "" {
			children[element.ParentID] = append(children[element.ParentID], element.ID)
		}
	}
	for i, element := range elements {
		if element.Role != "description" || element.Name != "" {
			continue
		}
		parent := byID[element.ParentID]
		childIDs := children[element.ID]
		if nativeAXRole(parent) == "table" && len(childIDs) == 1 && byID[childIDs[0]].Role == "description" &&
			byID[childIDs[0]].Name == parent.Name && parent.Name != "" {
			elements[i].Role = "caption"
			continue
		}
		if parent.Role != "form" {
			continue
		}
		hasLabel, hasControl := false, false
		for _, childID := range childIDs {
			child := byID[childID]
			hasLabel = hasLabel || (child.Role == "description" && child.Name != "")
			hasControl = hasControl || child.Role == "textbox" || child.Role == "combobox"
		}
		if hasLabel && hasControl {
			elements[i].Role = "LabelText"
		}
	}
	return elements
}

func nativeAXRole(element computeruse.Element) string {
	switch element.Role {
	case "document":
		return "RootWebArea"
	case "description":
		if strings.TrimSpace(element.Name) == "•" {
			return "ListMarker"
		}
		return "StaticText"
	case "grid":
		return "table"
	case "gridcell":
		return "cell"
	case "group", "element":
		return "generic"
	default:
		return element.Role
	}
}

func addValuePatternText(elements []computeruse.Element) []computeruse.Element {
	derived := append([]computeruse.Element(nil), elements...)
	for _, element := range elements {
		if element.RoleSource == "" || element.Password || element.Value == "" {
			continue
		}
		switch element.Role {
		case "textbox":
			groupID := element.ID + ":value-group"
			textID := element.ID + ":value-text"
			derived = append(derived,
				computeruse.Element{ID: groupID, ParentID: element.ID, Role: "generic", Enabled: true, RoleSource: "uia_value_pattern"},
				computeruse.Element{ID: textID, ParentID: groupID, Role: "StaticText", Name: element.Value, Enabled: true, RoleSource: "uia_value_pattern"})
		case "combobox":
			derived = append(derived, computeruse.Element{ID: element.ID + ":value-option", ParentID: element.ID,
				Role: "option", Name: element.Value, Enabled: true, Selected: boolPointer(true), RoleSource: "uia_value_pattern"})
		}
	}
	return derived
}

func boolPointer(value bool) *bool { return &value }

func elementName(element computeruse.Element) string {
	if element.Role == "listitem" {
		return ""
	}
	if element.Name != "" {
		return element.Name
	}
	if !element.Password {
		return element.Value
	}
	return ""
}
