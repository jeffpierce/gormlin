//go:build windows || darwin || linux

package cef

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

// A hidden X11 tab can return to the same bounds while the worker reads
// its sibling. The native geometry revision changes on both transitions.
func (target platformAXTarget) checkGeometry(ctx context.Context, h *Host, handle Handle) error {
	if target.geometryRevision == 0 {
		return nil
	}
	after, err := nativeAXTarget(ctx, h, handle)
	if err != nil {
		return err
	}
	if after != target {
		return &ReadError{Code: "stale_context", Cause: fmt.Sprintf(
			"browser geometry changed during accessibility read (%d to %d)", target.geometryRevision, after.geometryRevision)}
	}
	return nil
}

// selectDocumentSubtree keeps the page's document subtree from a platform
// window tree: the "document" node (UIA Document, macOS AXWebArea) with the
// largest subtree, so window frames, groups and nested frames' own document
// nodes never become the page root. The selected root loses its parent.
func selectDocumentSubtree(elements []computeruse.Element) ([]computeruse.Element, error) {
	children := make(map[string][]string, len(elements))
	documentRoots := make([]string, 0, 2)
	for _, element := range elements {
		if element.ParentID != "" {
			children[element.ParentID] = append(children[element.ParentID], element.ID)
		}
		if element.Role == "document" {
			documentRoots = append(documentRoots, element.ID)
		}
	}
	if len(documentRoots) == 0 {
		return nil, fmt.Errorf("platform accessibility tree has no document root")
	}
	subtree := func(root string) map[string]bool {
		visited, queue := map[string]bool{}, []string{root}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if visited[id] {
				continue
			}
			visited[id] = true
			queue = append(queue, children[id]...)
		}
		return visited
	}
	rootID, pageIDs := "", map[string]bool(nil)
	for _, candidate := range documentRoots {
		if visited := subtree(candidate); len(visited) > len(pageIDs) {
			rootID, pageIDs = candidate, visited
		}
	}
	page := make([]computeruse.Element, 0, len(pageIDs))
	for _, element := range elements {
		if !pageIDs[element.ID] {
			continue
		}
		if element.ID == rootID {
			element.ParentID = ""
		}
		page = append(page, element)
	}
	return page, nil
}
