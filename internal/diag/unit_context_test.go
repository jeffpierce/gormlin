package diag

import (
	"context"
	"log/slog"
	"testing"
)

// A unit handed to another context starts its children there, and a nil
// context or unit is tolerated.
func TestContextWithUnitCarriesTheUnit(t *testing.T) {
	_, parent := StartUnit(context.Background(), slog.New(slog.DiscardHandler), UnitSpec{Kind: "test.parent"})
	defer parent.End(nil)
	if got := UnitFrom(ContextWithUnit(nil, nil)); got != nil {
		t.Fatalf("nil ctx and unit carried %v", got)
	}
	_, child := StartUnit(ContextWithUnit(context.Background(), parent), slog.New(slog.DiscardHandler), UnitSpec{Kind: "test.child"})
	defer child.End(nil)
	if child.TraceID() != parent.TraceID() || child.parentID != parent.UnitID() {
		t.Fatalf("child trace=%s parent=%s; want %s/%s", child.TraceID(), child.parentID, parent.TraceID(), parent.UnitID())
	}
}
