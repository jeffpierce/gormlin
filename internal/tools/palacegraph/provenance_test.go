package palacegraph

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestContextHandlerOmitsTheSeparateProvenanceBlock(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	result, err := invoke(t, &stubGraphContext{}, `{"action":"context","database":"fixture","seed_ids":[4]}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Content, `"provenance"`) {
		t.Fatalf("host provenance was returned to the agent: %s", result.Content)
	}
	if !strings.Contains(result.Content, `"truncated":true`) {
		t.Fatalf("actionable completeness state was lost: %s", result.Content)
	}
	for _, field := range []string{`"sequence":7`, `"digest":"digest-abc"`, `"graph_revision":12`, `"observed_at":"2026-09-22T00:00:00Z"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("context provenance missing from log %s: %s", field, logs.String())
		}
	}
}

func TestQueryAndMutationHandlersOmitSeparateProvenanceBlocks(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	query, err := invoke(t, nil, `{"action":"query","database":"fixture","memory_id":4}`)
	if err != nil || strings.Contains(query.Content, `"provenance"`) {
		t.Fatalf("query result contains a separate provenance block: %s (%v)", query.Content, err)
	}
	mutation, err := invoke(t, nil, `{"action":"link","database":"fixture","source_id":4,"target_id":9,"relation_type":"related","strength":0.5}`)
	if err != nil || strings.Contains(mutation.Content, `"provenance"`) {
		t.Fatalf("mutation result contains a separate provenance block: %s (%v)", mutation.Content, err)
	}
	if !strings.Contains(mutation.Content, `"command_id"`) {
		t.Fatalf("replay identity was removed from the mutation receipt: %s", mutation.Content)
	}
	for _, field := range []string{`"root_id"`, `"graph_revision"`, `"observed_at"`, `"command_id"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("graph provenance missing from log %s: %s", field, logs.String())
		}
	}
}
