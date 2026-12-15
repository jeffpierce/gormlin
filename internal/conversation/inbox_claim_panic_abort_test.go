package conversation

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A claim write that panics after its line reached the file leaves the claim
// undone in memory; the background writer must also write its abort line, or
// recovery reads the wake as claimed after a restart.
func TestClaimWritePanicAfterAppendWritesAbort(t *testing.T) {
	ctx := context.Background()
	s, target, items := claimFixture(t)
	marker := &struct{ label string }{"sync panic"}
	armed := &atomic.Bool{}
	previous := transcriptFileSync
	transcriptFileSync = func(file *os.File) error {
		if armed.CompareAndSwap(true, false) {
			_ = file.Close() // the panic skips writeTranscriptBytes' own close
			panic(marker)
		}
		return previous(file)
	}
	t.Cleanup(func() { transcriptFileSync = previous })
	f := s.flight()
	scope, flush := stateNotificationScope(ctx)
	var observed any
	var a *inboxClaimAttempt
	func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		defer func() {
			observed = recover()
			a = f.inbox[items[0].ItemID].claim
		}()
		armed.Store(true)
		_, _ = s.beginInboxClaimLocked(scope, f, items, seam.NewOpaqueID(), "next_turn", 0)
	}()
	flush()
	if observed != marker || a == nil || !a.ioPanic {
		t.Fatalf("panic=%v claim=%v", observed, a)
	}
	if err := s.RecoverInbox(ctx, target.ConversationID, nil); err != nil {
		t.Fatalf("recovery after a panicked claim write: %v", err)
	}
	claimSettleWG.Wait()
	for _, item := range items {
		if got, ok := s.ReadInboxItem(item.ItemID); !ok || got.State != "pending" {
			t.Fatalf("item after the undone claim: %+v", got)
		}
	}
	claims, aborts := claimLinesOnDisk(t, s, target.ConversationID, a.id)
	if claims != 1 || aborts != 1 {
		t.Fatalf("claim id %s on disk: claims=%d aborts=%d; want 1 and 1", a.id, claims, aborts)
	}
}

// claimLinesOnDisk counts the goal and job wake claim and abort lines of one
// claim in the transcript file itself, not in the cached read window.
func claimLinesOnDisk(t *testing.T, s *Store, conversation, claimID seam.OpaqueID) (claims, aborts int) {
	t.Helper()
	path, _, err := s.transcriptFiles.path(string(conversation))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<24)
	for scanner.Scan() {
		var line transcriptFileLine
		if json.Unmarshal(scanner.Bytes(), &line) != nil || line.Kind != factKinds || (line.Fact != goalWakeFactName && line.Fact != jobResultWakeFact) {
			continue
		}
		var fact struct {
			Phase   string        `json:"phase"`
			ClaimID seam.OpaqueID `json:"claim_id"`
		}
		if err := json.Unmarshal(line.Value, &fact); err != nil {
			t.Fatal(err)
		}
		switch {
		case fact.ClaimID != claimID:
		case fact.Phase == "claim_aborted":
			aborts++
		default:
			claims++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return claims, aborts
}
