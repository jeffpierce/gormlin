package seam

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// DecodeWorkerRecoveryRequest is the single strict action vocabulary for the
// model-facing handler and the durable conversation/DAG guards.
func DecodeWorkerRecoveryRequest(raw []byte) (WorkerRecoveryRequest, error) {
	var r WorkerRecoveryRequest
	if len(raw) > 64<<10 || !utf8.Valid(raw) {
		return r, errors.New("worker_recovery requires at most 64 KiB of UTF-8 JSON")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return r, errors.New("worker_recovery arguments must be an object")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(&struct{}{}) != io.EOF {
		return r, errors.New("invalid worker_recovery arguments")
	}
	allowed := map[string]bool{"action": true, "operation_id": true}
	requiredIDs := []OpaqueID{r.OperationID}
	switch r.Action {
	case "inspect_native":
	case "abandon_native":
		for _, k := range []string{"expected_head_id", "expected_generation", "observation_id", "acknowledge_uncertainty"} {
			allowed[k] = true
		}
		requiredIDs = append(requiredIDs, r.ExpectedHeadID, r.ObservationID)
		if r.ExpectedGeneration == nil || *r.ExpectedGeneration < 0 || r.AcknowledgeUncertainty == nil {
			return r, errors.New("abandon_native requires exact head, generation, observation and an explicit uncertainty acknowledgment boolean")
		}
	case "retry_native":
		for _, k := range []string{"run_id", "task_id", "expected_attempt_id", "native_abandon_receipt_id", "acknowledge_unknown_outcome"} {
			allowed[k] = true
		}
		requiredIDs = append(requiredIDs, r.RunID, r.TaskID, r.ExpectedAttemptID, r.NativeAbandonReceiptID)
		if r.AcknowledgeUnknownOutcome == nil {
			return r, errors.New("retry_native requires an explicit unknown-outcome acknowledgment boolean")
		}
	default:
		return r, errors.New("unknown worker_recovery action")
	}
	for key := range fields {
		if !allowed[key] {
			return r, errors.New("worker_recovery field is not allowed for this action: " + key)
		}
	}
	for _, id := range requiredIDs {
		if strings.TrimSpace(string(id)) == "" || len(id) > 512 {
			return r, errors.New("worker_recovery requires complete bounded source identities")
		}
	}
	return r, nil
}

// All admitted recovery fields are typed scalar values. Encoding the strict
// request gives one argument form regardless of JSON whitespace/key order.
func CanonicalWorkerRecoveryArguments(raw []byte) ([]byte, error) {
	r, err := DecodeWorkerRecoveryRequest(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(r)
}
