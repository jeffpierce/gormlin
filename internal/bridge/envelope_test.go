package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEnvelopeOutboundDecode(t *testing.T) {
	inner := map[string]any{"command_id": "cmd-1", "stream": true}
	kind, payload := OutboundWire(KindCommand, SchemaMessageSend, "corr-1", inner)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal(Outbound payload): %v", err)
	}

	got, err := Decode(kind, raw)
	if err != nil {
		t.Fatalf("Decode(Outbound payload): %v", err)
	}
	if got.Kind != KindCommand || got.SchemaVersion != SchemaMessageSend || got.CorrelationID != "corr-1" {
		t.Fatalf("decoded envelope = %+v", got)
	}
	var gotInner map[string]any
	if err := json.Unmarshal(got.Payload, &gotInner); err != nil {
		t.Fatalf("json.Unmarshal(decoded payload): %v", err)
	}
	if want := map[string]any{"command_id": "cmd-1", "stream": true}; !reflect.DeepEqual(gotInner, want) {
		t.Fatalf("decoded inner payload = %#v, want %#v", gotInner, want)
	}
	t.Logf("round-trip kind=%s schema=%s correlation_id=%s payload_bytes=%d", got.Kind, got.SchemaVersion, got.CorrelationID, len(got.Payload))
}

func TestEnvelopeDecodeValidation(t *testing.T) {
	tests := []struct {
		name      string
		kind      string
		raw       json.RawMessage
		wantField string
		wantSize  bool
	}{
		{
			name:      "invalid kind",
			kind:      "bogus",
			raw:       json.RawMessage(`{"schema_version":"gormlin.message.send.v1","correlation_id":"corr","payload":{}}`),
			wantField: "kind",
		},
		{
			name:      "missing correlation",
			kind:      "command",
			raw:       json.RawMessage(`{"schema_version":"gormlin.message.send.v1","payload":{}}`),
			wantField: "correlation_id",
		},
		{
			name:      "oversize",
			kind:      "command",
			raw:       bytes.Repeat([]byte("x"), MaxRawMessageBytes+1),
			wantField: "raw",
			wantSize:  true,
		},
		{
			name:      "non-object payload",
			kind:      "command",
			raw:       json.RawMessage(`{"schema_version":"gormlin.message.send.v1","correlation_id":"corr","payload":[]}`),
			wantField: "payload",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Decode(test.kind, test.raw)
			if err == nil {
				t.Fatal("Decode() error = nil")
			}
			var decodeErr *DecodeError
			if !errors.As(err, &decodeErr) {
				t.Fatalf("Decode() error type = %T, want *DecodeError", err)
			}
			if decodeErr.Field != test.wantField {
				t.Fatalf("DecodeError.Field = %q, want %q", decodeErr.Field, test.wantField)
			}
			if test.wantSize && (decodeErr.Size != MaxRawMessageBytes+1 || decodeErr.Limit != MaxRawMessageBytes) {
				t.Fatalf("DecodeError size/limit = %d/%d, want %d/%d", decodeErr.Size, decodeErr.Limit, MaxRawMessageBytes+1, MaxRawMessageBytes)
			}
			t.Logf("error=%T field=%s: %v", err, decodeErr.Field, err)
		})
	}
}

func TestEnvelopeDecodeDefaultsMissingPayload(t *testing.T) {
	got, err := Decode("query", json.RawMessage(`{"schema_version":"gormlin.diagnostic.snapshot.v1","correlation_id":"corr"}`))
	if err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if !bytes.Equal(got.Payload, []byte(`{}`)) {
		t.Fatalf("Payload = %s, want {}", got.Payload)
	}
}

func TestEnvelopeKnownSchema(t *testing.T) {
	tests := []struct {
		name   string
		kind   Kind
		schema string
		want   bool
	}{
		{name: "send command", kind: KindCommand, schema: SchemaMessageSend, want: true},
		{name: "cancel command", kind: KindCommand, schema: SchemaMessageCancel, want: true},
		{name: "accepted event", kind: KindEvent, schema: SchemaMessageAccepted, want: true},
		{name: "stream event", kind: KindEvent, schema: SchemaMessageStream, want: true},
		{name: "result event", kind: KindEvent, schema: SchemaMessageResult, want: true},
		{name: "error event", kind: KindEvent, schema: SchemaMessageError, want: true},
		{name: "host ready event", kind: KindEvent, schema: SchemaHostReady, want: true},
		{name: "host diagnostics query", kind: KindQuery, schema: SchemaHostDiagnostics, want: true},
		{name: "retired diagnostic snapshot query", kind: KindQuery, schema: SchemaDiagnosticSnapshot, want: false},
		{name: "transcript query", kind: KindQuery, schema: SchemaTranscriptLoad, want: true},
		{name: "host diagnostics reply", kind: KindReply, schema: SchemaHostDiagnostics, want: true},
		{name: "retired diagnostic snapshot reply", kind: KindReply, schema: SchemaDiagnosticSnapshot, want: false},
		{name: "transcript reply", kind: KindReply, schema: SchemaTranscriptLoad, want: true},
		{name: "bridge error reply", kind: KindReply, schema: SchemaBridgeError, want: true},
		{name: "event schema on command", kind: KindCommand, schema: SchemaHostReady, want: false},
		{name: "unknown schema", kind: KindEvent, schema: "gormlin.message.unknown.v1", want: false},
		{name: "cancel reply", kind: KindReply, schema: SchemaMessageCancel, want: true},
		{name: "unknown kind", kind: Kind("bogus"), schema: SchemaMessageSend, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := KnownSchema(test.kind, test.schema); got != test.want {
				t.Fatalf("KnownSchema(%q, %q) = %t, want %t", test.kind, test.schema, got, test.want)
			}
		})
	}
}

func TestEnvelopeUnknownSchemaErrorAndReply(t *testing.T) {
	seen := Envelope{Kind: KindEvent, SchemaVersion: "gormlin.message.future.v1", CorrelationID: "seen-corr"}
	typed := UnknownSchemaError(seen)
	if typed.Code != CodeBridgeUnknownSchema || typed.Phase != seam.PhaseValidation || typed.Retryability != seam.RetryNever {
		t.Fatalf("UnknownSchemaError() = %+v", typed)
	}

	kind, payload := ErrorReply("corr-2", typed.Code, typed.Message, seen)
	if kind != string(KindReply) {
		t.Fatalf("ErrorReply() kind = %q, want %q", kind, KindReply)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal(ErrorReply payload): %v", err)
	}
	decoded, err := Decode(kind, raw)
	if err != nil {
		t.Fatalf("Decode(ErrorReply payload): %v", err)
	}
	if decoded.SchemaVersion != SchemaBridgeError || decoded.CorrelationID != "corr-2" {
		t.Fatalf("decoded bridge error envelope = %+v", decoded)
	}
	var got BridgeErrorPayload
	if err := json.Unmarshal(decoded.Payload, &got); err != nil {
		t.Fatalf("json.Unmarshal(bridge error payload): %v", err)
	}
	if got.Code != CodeBridgeUnknownSchema || got.CorrelationID != "corr-2" || got.SchemaVersionSeen != seen.SchemaVersion || string(got.KindSeen) != string(seen.Kind) {
		t.Fatalf("bridge error payload = %+v", got)
	}
	t.Logf("reply kind=%s schema=%s code=%s seen_kind=%s", kind, decoded.SchemaVersion, got.Code, got.KindSeen)
}
