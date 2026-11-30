package message

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// attemptRecord writes one message.provider_attempt event with the fields the
// retry loop records (noteHTTPAttempt) and returns the decoded unit.end
// record with its fields merged in at the top level, and the record's whole
// JSON as written.
func attemptRecord(t *testing.T, job *dispatchJob, binding seam.BindingCoordinate, result seam.DispatchOutcome,
	failure provider.HTTPRetryFailure, retryable bool, wait, total time.Duration, decision, cause string, err error) (map[string]any, string) {
	t.Helper()
	var logs bytes.Buffer
	_, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
		diag.UnitSpec{Kind: UnitKindProviderAttempt, Module: seam.ModuleMessage, OperationID: job.op.operationID})
	noteHTTPAttempt(unit, job, binding, result, failure, retryable, 1, wait, total, decision, cause, 0, err)
	end := providerAttemptEnd{unit: unit, result: result, dispatchErr: err}
	if retryable {
		end.failure = failure
	}
	_ = end.terminal(err)
	unit.End(&end.err)
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var decoded map[string]any
		if json.Unmarshal([]byte(line), &decoded) != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if decoded["msg"] != diag.UnitEventMessage || decoded["unit_kind"] != UnitKindProviderAttempt {
			continue
		}
		record := map[string]any{}
		for k, v := range decoded {
			record[k] = v
		}
		fields, _ := decoded["fields"].(map[string]any)
		for k, v := range fields {
			record[k] = v
		}
		return record, line
	}
	t.Fatalf("no %s event in %q", UnitKindProviderAttempt, logs.String())
	return nil, ""
}
