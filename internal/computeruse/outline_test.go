package computeruse

import "testing"

// The outline is what the model reads and its eN references are what the model sends back:
// both sides of that contract are pinned here.
func TestOutlineLinesAndReferences(t *testing.T) {
	yes, no := true, false
	elements := []Element{
		{ID: "ax:w|", Role: "window", Name: "Inbox", Enabled: true, Bounds: Rect{X: 10, Y: 20, Width: 800, Height: 600}},
		{ID: "ax:w|0", ParentID: "ax:w|", Role: "edit", Name: "Search", Value: "q \"x\"", Patterns: []string{"value"}, Enabled: true, Focused: true, ReadOnly: &no, AutomationID: "search", Bounds: Rect{X: 12, Y: 24, Width: 200, Height: 22}},
		{ID: "ax:w|1", ParentID: "ax:w|", Role: "list", Enabled: true, Offscreen: true},
		{ID: "ax:w|1,0", ParentID: "ax:w|1", Role: "row", Name: "Mail one", Patterns: []string{"select"}, Selected: &yes, Enabled: false, ClassName: "AXRow", Bounds: Rect{X: 12, Y: 60, Width: 300, Height: 40}},
		{ID: "ax:w|2", ParentID: "ax:w|", Role: "edit", Name: "Password", Value: "secret", Password: true, Enabled: true},
	}
	want := "window \"Inbox\" [e1] @10,20 800x600\n" +
		" edit \"Search\" [e2] value=\"q \\\"x\\\"\" value focused editable id=\"search\" @12,24 200x22\n" +
		" list [e3] offscreen\n" +
		"  row \"Mail one\" [e4] select disabled selected class=AXRow @12,60 300x40\n" +
		" edit \"Password\" [e5] password\n"
	if got := Outline(elements); got != want {
		t.Fatalf("outline:\n%s\nwant:\n%s", got, want)
	}
	if id, ok := observedElementID(elements, "e4"); !ok || id != "ax:w|1,0" {
		t.Fatalf("e4 resolved to %q, %v", id, ok)
	}
	for _, ref := range []string{"", "e", "e0", "e6", "e04", "x4", "ax:w|1,0", "e-1"} {
		if id, ok := observedElementID(elements, ref); ok {
			t.Fatalf("reference %q resolved to %q", ref, id)
		}
	}
}
