package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func largePalaceMutationEnvelope(t *testing.T) json.RawMessage {
	t.Helper()
	padding := bytes.Repeat([]byte("x"), MaxRawMessageBytes)
	body := struct {
		SchemaVersion string          `json:"schema_version"`
		CorrelationID string          `json:"correlation_id"`
		Payload       json.RawMessage `json:"payload"`
	}{
		SchemaVersion: SchemaPalaceMemoryMutate,
		CorrelationID: "large-memory-edit",
		Payload:       json.RawMessage(`{"padding":"` + string(padding) + `"}`),
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal(large mutation envelope): %v", err)
	}
	if len(raw) <= MaxRawMessageBytes || len(raw) > seam.PalaceMemoryMaxJSONBytes {
		t.Fatalf("fixture size = %d, want (%d,%d]", len(raw), MaxRawMessageBytes, seam.PalaceMemoryMaxJSONBytes)
	}
	return raw
}

func TestDecodeAllowsOnlyLargePalaceMutationCommands(t *testing.T) {
	raw := largePalaceMutationEnvelope(t)
	if _, err := Decode(string(KindCommand), raw); err != nil {
		t.Fatalf("large Palace mutation command rejected: %v", err)
	}

	if _, err := Decode(string(KindQuery), raw); err == nil {
		t.Fatal("large Palace mutation payload accepted on the query lane")
	}
	ordinary := bytes.Replace(raw, []byte(SchemaPalaceMemoryMutate), []byte(SchemaMessageSend), 1)
	if _, err := Decode(string(KindCommand), ordinary); err == nil {
		t.Fatal("large ordinary command accepted beyond the 1 MiB limit")
	}
}

func TestDecodeRejectsBeyondPalaceMutationHardCap(t *testing.T) {
	raw := make([]byte, seam.PalaceMemoryMaxJSONBytes+1)
	_, err := Decode(string(KindCommand), raw)
	if err == nil {
		t.Fatal("message beyond the Palace mutation hard cap was accepted")
	}
	var decodeErr *DecodeError
	if !errors.As(err, &decodeErr) {
		t.Fatalf("Decode() error = %T, want *DecodeError", err)
	}
	if decodeErr.Size != len(raw) {
		t.Fatalf("DecodeError.Size = %d, want %d", decodeErr.Size, len(raw))
	}
}
