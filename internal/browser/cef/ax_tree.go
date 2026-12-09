//go:build windows || darwin || linux

package cef

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

type nativeAXNode struct {
	ID         string             `json:"nodeId"`
	ParentID   string             `json:"parentId,omitempty"`
	ChildIDs   []string           `json:"childIds,omitempty"`
	Role       nativeAXValue      `json:"role"`
	Name       nativeAXValue      `json:"name"`
	Properties []nativeAXProperty `json:"properties,omitempty"`
}

type nativeAXValue struct {
	Value any `json:"value"`
}

type nativeAXProperty struct {
	Name  string        `json:"name"`
	Value nativeAXValue `json:"value"`
}

func nativeAXNodes(elements []computeruse.Element) ([]nativeAXNode, error) {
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
		node := nativeAXNode{ID: element.ID, ParentID: element.ParentID, ChildIDs: children[element.ID],
			Role: nativeAXValue{Value: element.Role}, Name: nativeAXValue{Value: element.Name}}
		add := func(name string, value any) {
			node.Properties = append(node.Properties, nativeAXProperty{Name: name, Value: nativeAXValue{Value: value}})
		}
		add("disabled", !element.Enabled)
		add("focused", element.Focused)
		if element.Selected != nil {
			add("selected", *element.Selected)
		}
		if element.ExpandState != "" {
			add("expanded", element.ExpandState == "expanded")
		}
		if element.ToggleState != "" {
			switch element.ToggleState {
			case "on":
				add("checked", true)
			case "off":
				add("checked", false)
			case "indeterminate":
				add("checked", "mixed")
			}
		}
		if element.ReadOnly != nil {
			add("readonly", *element.ReadOnly)
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}
