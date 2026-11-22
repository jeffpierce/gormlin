package seam

import (
	"strings"
	"testing"
)

// A batch of child results opens with one digest; each result still follows
// whole under its own label, and a single result is delivered as before.
func TestInboxContentChildResultDigest(t *testing.T) {
	item := func(id, result, env string) InboxItem {
		return InboxItem{ItemID: OpaqueID(id), Origin: InboxOriginAgent, SourceRef: "child result " + result,
			ChildResult: &InboxChildResult{Kind: InboxChildResultV1, ResultID: OpaqueID(result)}, Content: TextContent(env)}
	}
	full := `{"schema_version":"gormlin.work.child-result-input.v1","observation":{"outcome":"completed","child":{"conversation_id":"c1"},"transcript":{"final_text":"present"}}}`
	compact := `{"schema_version":"gormlin.work.child-result-input.v1","observation":{"outcome":"failed","child":{"conversation_id":"c2"},"final_text":"absent"}}`
	one := InboxContent([]InboxItem{item("i1", "r1", full)})
	if len(one.Blocks) != 2 || strings.Contains(one.Blocks[0].Text, "delivered together") {
		t.Fatalf("single result changed: %+v", one.Blocks)
	}
	two := InboxContent([]InboxItem{item("i1", "r1", full), {ItemID: "op", Origin: InboxOriginOperator, Content: TextContent("hi")}, item("i2", "r2", compact)})
	if len(two.Blocks) != 6 {
		t.Fatalf("blocks = %d, want digest + 2x(label,envelope) + operator", len(two.Blocks))
	}
	digest := two.Blocks[0].Text
	for _, want := range []string{"2 child results delivered together", "1. result_id=r1 inbox_item=i1 outcome=completed final_text=present child_conversation_id=c1",
		"2. result_id=r2 inbox_item=i2 outcome=failed final_text=absent child_conversation_id=c2"} {
		if !strings.Contains(digest, want) {
			t.Fatalf("digest missing %q:\n%s", want, digest)
		}
	}
	if two.Blocks[2].Text != full || two.Blocks[5].Text != compact {
		t.Fatal("a grouped result's own content changed")
	}
}
