package conversation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One result has one publication owner at a time; another result is never held.
func TestPublicationOwnerIsExclusivePerResult(t *testing.T) {
	st := &childState{}
	finish, err := claimChildPublication(st, "result")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := claimChildPublication(st, "result"); err == nil {
		again()
		t.Fatal("a second owner took the same result")
	}
	other, err := claimChildPublication(st, seam.OpaqueID("unrelated"))
	if err != nil {
		t.Fatalf("an unrelated result was held: %v", err)
	}
	other()
	finish()
	again, err := claimChildPublication(st, "result")
	if err != nil {
		t.Fatalf("the result stayed claimed after its owner finished: %v", err)
	}
	again()
}
