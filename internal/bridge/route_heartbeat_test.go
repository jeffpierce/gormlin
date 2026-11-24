package bridge

import (
	"encoding/json"
	"testing"
)

func TestHeartbeatScheduleRevisionIsAnIgnoredLegacyEcho(t *testing.T) {
	for _, raw := range []string{
		`{"action":"delete","delete":{"command_id":"d","schedule_id":"s"}}`,
		`{"action":"delete","delete":{"command_id":"d","schedule_id":"s","expected_revision":1}}`,
	} {
		request, err := decodeHeartbeatRequest(Envelope{Payload: json.RawMessage(raw)})
		if err != nil || request.Delete == nil || request.Delete.ScheduleID != "s" || request.Delete.CommandID != "d" {
			t.Fatalf("delete request did not retain its exact target: %+v, %v", request.Delete, err)
		}
	}
	for _, raw := range []string{
		`{"action":"update","update":{"command_id":"u","schedule_id":"s","interval_seconds":60,"enabled":true}}`,
		`{"action":"update","update":{"command_id":"u","schedule_id":"s","interval_seconds":60,"enabled":true,"expected_revision":1}}`,
	} {
		request, err := decodeHeartbeatRequest(Envelope{Payload: json.RawMessage(raw)})
		if err != nil || request.Update == nil || request.Update.ScheduleID != "s" || request.Update.CommandID != "u" ||
			request.Update.IntervalSeconds != 60 || !request.Update.Enabled {
			t.Fatalf("update request did not retain its exact target and draft: %+v, %v", request.Update, err)
		}
	}
	if _, err := decodeHeartbeatRequest(Envelope{Payload: json.RawMessage(`{"action":"delete","delete":{"schedule_id":"s","unknown":true}}`)}); err == nil {
		t.Fatal("unrecognized delete field was accepted")
	}
}
