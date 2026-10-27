package joboutput

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEmptyOutputWireUsesArrays(t *testing.T) {
	ctx, store, target, owner := newFixture(t)
	if _, err := store.Open(ctx, target, owner); err != nil {
		t.Fatal(err)
	}
	page, err := store.Read(ctx, seam.JobOutputQuery{JobTarget: target})
	if err != nil {
		t.Fatal(err)
	}
	assertArrayField(t, page, "parts")
	assertArrayField(t, page.Coverage, "loss_reasons")
	if page.Parts == nil || page.Coverage.LossReasons == nil {
		t.Fatal("public output slices must be non-nil")
	}
}

func assertArrayField(t *testing.T, value any, field string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields[field]) == "null" || len(fields[field]) == 0 || fields[field][0] != '[' {
		t.Fatalf("%s is not a JSON array: %s", field, fields[field])
	}
}
