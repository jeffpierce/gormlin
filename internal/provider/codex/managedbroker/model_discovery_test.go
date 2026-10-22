package managedbroker

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func TestModelDiscoveryParticipantAllowsOnlyUnboundModelList(t *testing.T) {
	b := &broker{participants: map[*Participant]bool{}, threads: map[string]*Participant{}, fences: map[string]bool{}, pendingTurns: map[string]*Participant{}}
	p := &Participant{broker: b, spec: Spec{Kind: "model-discovery"}}
	for _, tc := range []struct {
		name, method, thread, turn, expected string
		wantErr                              bool
	}{
		{name: "model list", method: appserver.MethodModelList},
		{name: "thread start", method: appserver.MethodThreadStart, wantErr: true},
		{name: "model list with thread", method: appserver.MethodModelList, thread: "thread-1", wantErr: true},
		{name: "model list with turn", method: appserver.MethodModelList, turn: "turn-1", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := p.admitRequestLocked(tc.method, tc.thread, tc.turn, tc.expected)
			if (err != nil) != tc.wantErr {
				t.Fatalf("admitRequestLocked() error = %v, wantErr %t", err, tc.wantErr)
			}
		})
	}
}
