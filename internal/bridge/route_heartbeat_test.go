package bridge

import (
	"encoding/json"
	"testing"
)

// Schedules are edited and deleted by schedule_id alone; a revision field is
// an unknown field like any other.
func TestHeartbeatScheduleRequestsCarryNoRevision(t *testing.T) {
	request, err := decodeHeartbeatRequest(Envelope{Payload: json.RawMessage(`{"action":"delete","delete":{"command_id":"d","schedule_id":"s"}}`)})
	if err != nil || request.Delete == nil || request.Delete.ScheduleID != "s" || request.Delete.CommandID != "d" {
		t.Fatalf("delete request did not retain its exact target: %+v, %v", request.Delete, err)
	}
	request, err = decodeHeartbeatRequest(Envelope{Payload: json.RawMessage(`{"action":"update","update":{"command_id":"u","schedule_id":"s","interval_seconds":60,"enabled":true}}`)})
	if err != nil || request.Update == nil || request.Update.ScheduleID != "s" || request.Update.CommandID != "u" ||
		request.Update.IntervalSeconds != 60 || !request.Update.Enabled {
		t.Fatalf("update request did not retain its exact target and draft: %+v, %v", request.Update, err)
	}
	for _, raw := range []string{
		`{"action":"delete","delete":{"schedule_id":"s","unknown":true}}`,
		`{"action":"delete","delete":{"command_id":"d","schedule_id":"s","expected_revision":1}}`,
	} {
		if _, err := decodeHeartbeatRequest(Envelope{Payload: json.RawMessage(raw)}); err == nil {
			t.Fatalf("unrecognized field was accepted: %s", raw)
		}
	}
}
