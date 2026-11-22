package dag

import (
	"context"
	"strings"
	"testing"
)

// A task with no dependencies must get only its instructions: an empty
// dependency-context block was echoed back by models in a Linux witness.
func TestNoDependenciesMeansNoContextBlock(t *testing.T) {
	s := &Store{}
	in, err := s.dependencyContent(context.Background(), nil, &runDoc{}, "t1", "reply with exactly: alpha", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Blocks) != 1 || in.Blocks[0].Text != "reply with exactly: alpha" {
		t.Fatalf("blocks = %+v; want only the instructions", in.Blocks)
	}
	for _, b := range in.Blocks {
		if strings.Contains(b.Text, "dependency-context") {
			t.Fatalf("context block present: %q", b.Text)
		}
	}
}
