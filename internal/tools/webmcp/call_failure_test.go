package webmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// Sol (2): what the host audit knows about a WebMCP call's end reaches its
// unit event. A stop before delivery has no effect; a stop, timeout or host
// fault after dispatch, or any uncertain effect, is unknown and so reaches
// Recent problems (WARN or louder); a page's own answer stays routine.
func TestWebMCPAuditReachesTheUnitEvent(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		audit                  webmcp.Audit
		isError                bool
		level, outcome, effect string
	}{
		{"stopped before delivery", webmcp.Audit{Outcome: seam.WebMCPOutcomeCancelled, Delivery: seam.WebMCPDeliveryNotStarted,
			Code: seam.CodeCancelled, Cause: "stop_requested"}, true, "INFO", "cancelled", "none"},
		{"stopped after dispatch", webmcp.Audit{Outcome: seam.WebMCPOutcomeCancelled, Delivery: seam.WebMCPDeliveryDispatched,
			EffectUncertain: true, Code: seam.CodeCancelled, Cause: "stop_requested"}, true, "WARN", "cancelled", "unknown"},
		{"timeout", webmcp.Audit{Outcome: seam.WebMCPOutcomeTimeout, Delivery: seam.WebMCPDeliveryUncertain}, true, "ERROR", "timeout", "unknown"},
		{"host error", webmcp.Audit{Outcome: seam.WebMCPOutcomeHostError, Delivery: seam.WebMCPDeliveryDispatched}, true, "ERROR", "failed", "unknown"},
		{"ok but effect uncertain", webmcp.Audit{Outcome: seam.WebMCPOutcomeOK, Delivery: seam.WebMCPDeliveryUncertain}, false, "WARN", "completed", "unknown"},
		{"page error", webmcp.Audit{Outcome: seam.WebMCPOutcomePageError, Delivery: seam.WebMCPDeliveryDispatched}, true, "INFO", "completed", "observed"},
	} {
		var logs bytes.Buffer
		_, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
			diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
		result, err := frameCall(context.Background(), tc.audit, map[string]any{"ok": !tc.isError}, tc.isError, false)
		if err != nil {
			t.Fatalf("%s: frameCall: %v", tc.name, err)
		}
		tools.RecordCall(unit, tools.ToolCall{Name: "webmcp"}, result)
		unit.End(nil)
		var event map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &event); err != nil {
			t.Fatalf("%s: %v %s", tc.name, err, logs.String())
		}
		if event["level"] != tc.level || event["outcome"] != tc.outcome || event["effect_state"] != tc.effect {
			t.Errorf("%s: event = %s", tc.name, logs.String())
		}
	}
}

// Dot (bb944b1): the service no longer alerts for an undeliverable or flooded
// call, so the call's one event must carry the whole cause: the qualifier after
// the colon, the host's detail and the call id.
func TestHostEndedCallKeepsItsWholeCause(t *testing.T) {
	for _, tc := range []struct {
		name, cause, detail, causeType string
		code                           seam.Code
		outcome                        seam.WebMCPOutcome
	}{
		{"undeliverable", seam.WebMCPCauseUndeliverable + seam.WebMCPUndeliverableStale, "", "undeliverable",
			seam.CodeWebMCPContextGone, seam.WebMCPOutcomeContextGone},
		{"events full", seam.WebMCPCauseDegraded, "the page sent too many messages for one call", "degraded",
			seam.CodeWebMCPUnavailable, seam.WebMCPOutcomeHostError},
	} {
		var logs bytes.Buffer
		ctx, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
			diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
		audit := webmcp.Audit{CallID: "call-1", Delivery: seam.WebMCPDeliveryDispatched, EffectUncertain: true,
			Outcome: tc.outcome, Code: tc.code, Cause: tc.cause}
		result, err := frameCall(ctx, audit, hostFailure{Code: tc.code, Cause: tc.cause, Detail: tc.detail,
			Delivery: audit.Delivery, EffectUncertain: true}, true, false)
		if err != nil {
			t.Fatalf("%s: frameCall: %v", tc.name, err)
		}
		tools.RecordCall(unit, tools.ToolCall{Name: "webmcp"}, result)
		unit.End(nil)
		var event map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &event); err != nil {
			t.Fatalf("%s: one event: %v %s", tc.name, err, logs.String())
		}
		cause, _ := event["cause"].(map[string]any)
		fields, _ := event["fields"].(map[string]any)
		detail, _ := cause["detail"].(string)
		chain, _ := json.Marshal(cause["chain"])
		if event["level"] != "ERROR" || event["effect_state"] != "unknown" || cause["type"] != tc.causeType ||
			!strings.Contains(detail, tc.cause) || !strings.Contains(string(chain), tc.detail) || fields["webmcp_call_id"] != "call-1" {
			t.Errorf("%s: event = %s", tc.name, logs.String())
		}
	}
}
