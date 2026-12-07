package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
)

// gormlin_bugs:485: the next-request estimate must advertise the same initial
// loads the send path does, or a Jobs worker's estimate leaves out dag.
func TestNextRequestEstimateCountsJobsWorkerInitialLoads(t *testing.T) {
	defs := []seam.ToolDefinition{
		{Name: "fs"}, {Name: "palace"}, {Name: "exec"},
		{Name: "dag", Description: "jobs and their workers", InputSchema: []byte(`{"type":"object","properties":{"action":{"type":"string"}}}`)},
		{Name: "browser"},
	}
	worker := seam.Transcript{Entries: []seam.TranscriptEntry{
		{Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman}},
		{Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated, ProducerKind: seam.DAGRunWorkProducerKind}},
	}}
	ordinary := seam.Transcript{Entries: []seam.TranscriptEntry{
		{Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated, ProducerKind: seam.DAGRunWorkProducerKind}},
		{Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman}},
	}}
	if got := estimateProducerKind(worker); got != seam.DAGRunWorkProducerKind {
		t.Fatalf("worker producer = %q", got)
	}
	if got := estimateProducerKind(ordinary); got != "" {
		t.Fatalf("ordinary producer = %q, want empty (latest turn decides)", got)
	}
	if got := estimateProducerKind(seam.Transcript{}); got != "" {
		t.Fatalf("empty transcript producer = %q", got)
	}
	if got := estimateProducerKind(seam.Transcript{Entries: []seam.TranscriptEntry{{}}}); got != "" {
		t.Fatalf("unretained origin producer = %q", got)
	}

	advertised := func(producer string) []seam.ToolDefinition {
		set := toolload.New(defs, initialToolLoads(producer, defs)...)
		if set == nil {
			t.Fatal("tool set not deferred")
		}
		out, _ := (&seam.HostToolControl{Definitions: defs, Deferral: set.Deferral()}).Advertised(false)
		return out
	}
	has := func(list []seam.ToolDefinition, name string) bool {
		for _, d := range list {
			if d.Name == name {
				return true
			}
		}
		return false
	}
	workerDefs, ordinaryDefs := advertised(estimateProducerKind(worker)), advertised(estimateProducerKind(ordinary))
	if !has(workerDefs, "dag") {
		t.Fatal("worker estimate leaves out the dag schema the send path advertises")
	}
	if has(ordinaryDefs, "dag") {
		t.Fatal("ordinary chat estimate counts dag, which its request defers")
	}
	if seam.EstimateToolDefinitionTokens(workerDefs) <= seam.EstimateToolDefinitionTokens(ordinaryDefs) {
		t.Fatal("worker estimate did not count dag's schema tokens")
	}
}
