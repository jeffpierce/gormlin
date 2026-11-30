package mcpclient

import (
	"context"
	"testing"
	"time"
)

// A session that ends on its own while the server's question is open (the
// connection was lost) stopped the call with "stopped_during_input", as if a
// person had stopped it. Nobody did: the call failed on the server's side with
// its effect unknown, so its event says that, at ERROR as any such failure. An
// end the manager asked for (Disable) is still a stop.
func TestSessionLostWithAQuestionOpenIsNotAStop(t *testing.T) {
	for _, tc := range []struct {
		name, cause, outcome, level string
		end                         func(rig *eventRig)
	}{
		{name: "lost", cause: "session_ended_during_input", outcome: "failed", level: "ERROR", end: func(rig *eventRig) {
			rig.manager.mu.Lock()
			session := rig.manager.servers["fixture"].current
			rig.manager.mu.Unlock()
			_ = session.client.Close() // the SDK session ends without the manager asking
		}},
		{name: "disabled", cause: "stopped_during_input", outcome: "cancelled", level: "WARN", end: func(rig *eventRig) {
			if _, err := rig.manager.Disable(context.Background(), "fixture"); err != nil {
				t.Errorf("disable: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig, questions := newAskingEventRig(t, false)
			ctx := callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", "")
			done := make(chan error, 1)
			go func() { _, err := rig.manager.Call(ctx, "fixture", "profile", nil); done <- err }()
			deadline := time.Now().Add(10 * time.Second)
			for len(questions.Pending()) == 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if len(questions.Pending()) == 0 {
				t.Fatal("the server's question never reached the card")
			}
			tc.end(rig)
			var err error
			select {
			case err = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("the call did not end")
			}
			cause, _ := CallCause(err)
			event := rig.onlyEvent()
			t.Logf("%s: err = %v; cause = %+v; outcome = %v; effect = %v; level = %v", tc.name, err, cause, event["outcome"], event["effect_state"], event["level"])
			if err == nil || cause.Type != tc.cause || event["outcome"] != tc.outcome || event["effect_state"] != "unknown" || event["level"] != tc.level {
				t.Fatalf("%s: event = %v", tc.name, event)
			}
		})
	}
}
