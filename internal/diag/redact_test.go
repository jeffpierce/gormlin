package diag

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestRedactHeader(t *testing.T) {
	tests := []struct {
		name      string
		sensitive bool
	}{
		{name: "Authorization", sensitive: true},
		{name: "proxy-authorization", sensitive: true},
		{name: "X-Api-Key", sensitive: true},
		{name: "cOoKiE", sensitive: true},
		{name: "set-cookie", sensitive: true},
		{name: "X-Session-ToKeN", sensitive: true},
		{name: "X-Client-SeCrEt", sensitive: true},
		{name: "Content-Type", sensitive: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := http.Header{
				test.name:     {"credential-or-ordinary-value", "second-value"},
				"Accept":      {"application/json"},
				"Empty-Value": nil,
			}
			before := cloneHeader(input)

			got := Redact(input)
			if !reflect.DeepEqual(input, before) {
				t.Fatalf("Redact mutated input: got %v, before %v", input, before)
			}

			wantValues := []string{"credential-or-ordinary-value", "second-value"}
			if test.sensitive {
				wantValues = []string{redactedValue}
			}
			if !reflect.DeepEqual(got[test.name], wantValues) {
				t.Fatalf("Redact(%q) = %v, want %v", test.name, got[test.name], wantValues)
			}
			if got["Accept"][0] != "application/json" {
				t.Fatalf("unrelated header = %v, want unchanged value", got["Accept"])
			}

			// A returned header is independent from both the input map and its
			// value slices.
			got["Accept"][0] = "changed"
			if input["Accept"][0] != "application/json" {
				t.Fatal("Redact returned an aliased unrelated value slice")
			}
		})
	}

	t.Logf("redacted all %d sensitive header-name cases; preserved unrelated values and input", 7)
}

func TestRedactMap(t *testing.T) {
	input := map[string]string{
		"Authorization":       "Bearer credential",
		"proxy-authorization": "Basic credential",
		"X-Api-Key":           "api-key",
		"COOKIE":              "session-cookie",
		"Set-Cookie":          "session=credential",
		"x-request-token":     "request-token",
		"X-Client-SECRET":     "client-secret",
		"Accept":              "application/json",
	}
	before := cloneStringMap(input)

	got := RedactMap(input)
	if !reflect.DeepEqual(input, before) {
		t.Fatalf("RedactMap mutated input: got %v, before %v", input, before)
	}
	for name, value := range got {
		if name == "Accept" {
			if value != "application/json" {
				t.Fatalf("unrelated map value = %q, want unchanged", value)
			}
			continue
		}
		if value != redactedValue {
			t.Fatalf("RedactMap(%q) = %q, want %q", name, value, redactedValue)
		}
	}

	got["Accept"] = "changed"
	if input["Accept"] != "application/json" {
		t.Fatal("RedactMap returned an aliased map")
	}
	t.Logf("redacted all %d sensitive map keys; preserved unrelated values and input", len(got)-1)
}

func TestRedactTextCredentialOutput(t *testing.T) {
	input := "ANTHROPIC_API_KEY=sk-ant-api03-123456789012345678901234 " +
		"OPENAI_API_KEY=sk-proj-abcdefghijklmnopqrstuvwxyz1234567890 " +
		"Authorization: Bearer visible-bearer-secret " +
		"sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456789012345678 " +
		"AIza123456789012345678901234567890123"
	got, count := RedactText(input)
	if count != 5 {
		t.Fatalf("RedactText replacements = %d, want 5: %q", count, got)
	}
	for _, secret := range []string{
		"sk-ant-api03-123456789012345678901234",
		"sk-proj-abcdefghijklmnopqrstuvwxyz1234567890",
		"visible-bearer-secret",
		"sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456789012345678",
		"AIza123456789012345678901234567890123",
	} {
		if strings.Contains(got, secret) {
			t.Fatalf("RedactText left credential-shaped value %q in %q", secret, got)
		}
	}
}

func TestPasswordAssignmentsRedactForOutputProjection(t *testing.T) {
	input := "password=synthetic-secret\npublic=visible\nDB_PASSWD:'quoted-secret' PASSWD=\"json-secret\""
	got, count := RedactText(input)
	if count != 3 || strings.Contains(got, "synthetic-secret") || strings.Contains(got, "quoted-secret") || strings.Contains(got, "json-secret") || !strings.Contains(got, "public=visible") {
		t.Fatalf("RedactText = (%q, %d), expected three password value replacements", got, count)
	}
	projected, projectedCount := RedactTextPreservingLength(input)
	if projectedCount != 3 || len(projected) != len(input) || strings.Contains(projected, "synthetic-secret") || !strings.Contains(projected, "public=visible") {
		t.Fatalf("length-preserving output = (%q, %d), want masked values and unchanged offsets", projected, projectedCount)
	}
	ordinary := "the password is required; no assignment was made"
	if safe, n := RedactText(ordinary); safe != ordinary || n != 0 {
		t.Fatalf("narrative password changed: (%q, %d)", safe, n)
	}
}

func TestLazyValue(t *testing.T) {
	var droppedCalls int
	discard := slog.New(&discardHandler{level: slog.LevelInfo})
	discard.Debug("dropped", "payload", LazyValue(func() string {
		droppedCalls++
		return "should-not-build"
	}))
	if droppedCalls != 0 {
		t.Fatalf("LazyValue calls for dropped record = %d, want 0", droppedCalls)
	}

	var emittedCalls int
	var output bytes.Buffer
	emitter := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo}))
	emitter.Info("emitted", "payload", LazyValue(func() string {
		emittedCalls++
		return "built"
	}))
	if emittedCalls != 1 {
		t.Fatalf("LazyValue calls for emitted record = %d, want 1", emittedCalls)
	}
	if !strings.Contains(output.String(), "payload=built") {
		t.Fatalf("emitted log = %q, want resolved payload", output.String())
	}
	t.Logf("discarded_calls=%d emitted_calls=%d", droppedCalls, emittedCalls)
}

func TestWithAndReceipt(t *testing.T) {
	tests := []struct {
		name           string
		module         string
		opID           string
		traceID        string
		want           []string
		mustNotContain []string
	}{
		{
			name:    "all identifiers",
			module:  "bridge",
			opID:    "op-123",
			traceID: "trace-456",
			want:    []string{"module=bridge", "op_id=op-123", "trace_id=trace-456", "receipt=true"},
		},
		{
			name:           "empty identifiers",
			module:         "diag",
			want:           []string{"module=diag", "receipt=true"},
			mustNotContain: []string{"op_id=", "trace_id="},
		},
		{
			name:   "empty module remains attached",
			module: "",
			want:   []string{"module=", "receipt=true"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			base := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo}))
			Receipt(With(base, test.module, test.opID, test.traceID)).Info("event")
			logLine := output.String()
			for _, want := range test.want {
				if !strings.Contains(logLine, want) {
					t.Fatalf("log = %q, missing %q", logLine, want)
				}
			}
			for _, unwanted := range test.mustNotContain {
				if strings.Contains(logLine, unwanted) {
					t.Fatalf("log = %q, unexpectedly contains %q", logLine, unwanted)
				}
			}
		})
	}

	t.Log("With attached module in every case; Receipt attached receipt=true")
}

type discardHandler struct {
	level slog.Level
}

func (h *discardHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *discardHandler) Handle(context.Context, slog.Record) error { return nil }

func (h *discardHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *discardHandler) WithGroup(string) slog.Handler { return h }

func cloneHeader(h http.Header) http.Header {
	out := make(http.Header, len(h))
	for name, values := range h {
		if values == nil {
			out[name] = nil
			continue
		}
		out[name] = append([]string(nil), values...)
	}
	return out
}

func cloneStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for key, value := range m {
		out[key] = value
	}
	return out
}

var _ slog.Handler = (*discardHandler)(nil)
