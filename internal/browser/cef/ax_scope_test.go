//go:build windows || darwin || linux

package cef

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

// A macOS page window reports AXWindow > AXGroup > AXWebArea; the page tree
// must start at the web area, not the window, as it does on Windows.
func TestSelectDocumentSubtreeDropsWindowFrame(t *testing.T) {
	elements := []computeruse.Element{
		{ID: "w", Role: "window"},
		{ID: "g", ParentID: "w", Role: "group"},
		{ID: "popup", ParentID: "w", Role: "document"},
		{ID: "page", ParentID: "g", Role: "document"},
		{ID: "b", ParentID: "page", Role: "button"},
		{ID: "frame", ParentID: "page", Role: "document"},
		{ID: "t", ParentID: "frame", Role: "text"},
	}
	page, err := selectDocumentSubtree(elements)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, element := range page {
		got[element.ID] = element.ParentID
	}
	want := map[string]string{"page": "", "b": "page", "frame": "page", "t": "frame"}
	if len(got) != len(want) {
		t.Fatalf("selected %v, want %v", got, want)
	}
	for id, parent := range want {
		if p, ok := got[id]; !ok || p != parent {
			t.Fatalf("selected %v, want %v", got, want)
		}
	}
	if _, err := selectDocumentSubtree(elements[:2]); err == nil {
		t.Fatal("a tree without a document root was accepted")
	}
}
