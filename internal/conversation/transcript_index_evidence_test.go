package conversation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTranscriptIndexDecisionEvidenceByWorkOrigin(t *testing.T) {
	ctx := context.Background()
	_, files, producer, first := replayDecisionFixture(t)
	second := first
	second.Command.CommandID = "cmd-second"
	second.Command.WorkOriginID = "origin-second"
	second.WorkOriginID = second.Command.WorkOriginID
	second.Observation.CommandID = second.Command.CommandID
	third := first
	third.Command.CommandID = "cmd-third"
	third.Observation.CommandID = third.Command.CommandID

	for _, decision := range []seam.WorkAdmissionDecision{first, second, third} {
		if err := files.appendWorkDecision(ctx, "conv", producer, decision); err != nil {
			t.Fatal(err)
		}
	}
	pin, _, err := files.acquireTranscriptIndex(ctx, "conv", transcriptIndexReadOptions{Requirement: transcriptIndexStrict})
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()

	var got []int
	_, err = pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceWorkOrigin("origin")}, func(loc transcriptIndexLocator) (bool, error) {
		got = append(got, loc.Ordinal)
		return true, nil
	})
	if err != nil || len(got) != 2 || got[0] != 2 || got[1] != 4 {
		t.Fatalf("origin postings = %v, err=%v; want [2 4]", got, err)
	}
	var other []int
	_, err = pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceWorkOrigin("origin-second")}, func(loc transcriptIndexLocator) (bool, error) {
		other = append(other, loc.Ordinal)
		return true, nil
	})
	if err != nil || len(other) != 1 || other[0] != 3 {
		t.Fatalf("second origin postings = %v, err=%v; want [3]", other, err)
	}
}

func TestTranscriptIndexDecisionOriginRequiresValidDecision(t *testing.T) {
	_, _, producer, decision := replayDecisionFixture(t)
	valid, err := json.Marshal(workReplayDecision{Version: 1, Producer: producer, Decision: decision})
	if err != nil {
		t.Fatal(err)
	}
	line := transcriptFileLine{ConversationID: "conv", Kind: factKinds, Fact: workDecisionFact, Value: valid}
	if evidence := transcriptEvidenceForLine(line); len(evidence.Keys) != 1 || evidence.Keys[0] != evidenceWorkOrigin("origin") {
		t.Fatalf("valid decision evidence = %+v", evidence)
	}

	var legacy map[string]any
	if err := json.Unmarshal(valid, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy["version"] = 0
	invalid, _ := json.Marshal(legacy)
	line.Value = invalid
	if evidence := transcriptEvidenceForLine(line); len(evidence.Keys) != 0 {
		t.Fatalf("invalid decision published new evidence: %+v", evidence)
	}
	line.Value = json.RawMessage(`{"decision":{"command":{"command_id":"cmd"}}}`)
	if evidence := transcriptEvidenceForLine(line); len(evidence.Keys) != 0 {
		t.Fatalf("legacy decision published new evidence: %+v", evidence)
	}
}

func TestTranscriptSidecarOldVersionRebuildsOnce(t *testing.T) {
	ctx := context.Background()
	files := &TranscriptFiles{root: t.TempDir(), quiet: true}
	path, transcriptID, err := files.path("conv")
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(transcriptFileLine{Version: transcriptFileVersion, ConversationID: "conv", TranscriptID: transcriptID,
		EntryID: "entry", Kind: "fact", Fact: "fixture", Value: json.RawMessage(`true`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	pin, _, err := files.acquireTranscriptIndex(ctx, "conv", transcriptIndexReadOptions{Requirement: transcriptIndexStrict})
	if err != nil {
		t.Fatal(err)
	}
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}

	manifestPath := transcriptSidecarPath(path)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest transcriptSidecarManifest
	if err := json.Unmarshal(raw[sha256.Size:], &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Snapshot.SidecarVersion = 1
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	checksum := sha256.Sum256(body)
	if err := os.WriteFile(manifestPath, append(checksum[:], body...), 0o600); err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	for range 2 {
		pin, _, err := files.acquireTranscriptIndex(ctx, "conv", transcriptIndexReadOptions{Requirement: transcriptIndexStrict})
		if err != nil {
			t.Fatal(err)
		}
		if err := pin.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if count := bytes.Count(logs.Bytes(), []byte("level=WARN msg=\"conversation transcript sidecar rebuild\"")); count != 1 {
		t.Fatalf("version mismatch rebuild WARN count=%d logs=%s", count, logs.String())
	}
	if !bytes.Contains(logs.Bytes(), []byte("cause=version_mismatch")) {
		t.Fatalf("version mismatch cause absent from rebuild log: %s", logs.String())
	}
}
