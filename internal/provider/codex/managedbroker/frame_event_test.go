package managedbroker

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

func TestImageSizedItemStartedPassesBrokerFrameQualification(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
	p.turn, p.turnIssued = "turn", true
	params := []byte(fmt.Sprintf(`{"threadId":"thread","turnId":"turn","item":{"id":"image-item","type":"userMessage","image":"%s"}}`, strings.Repeat("x", 702651)))
	b.routeLocked(managedprocess.Event{Method: appserver.NotifItemStarted, Params: params}, false)
	select {
	case event := <-p.events:
		defer event.Release()
		if len(event.Params) <= 512*1024 || len(event.Params) != len(params) {
			t.Fatalf("image event was not preserved through broker: got=%d want=%d", len(event.Params), len(params))
		}
	case <-p.done:
		t.Fatalf("broker rejected image-sized frame: %v", p.failure)
	default:
		t.Fatal("image-sized event was not delivered")
	}
}
