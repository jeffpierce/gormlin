package conversation

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// isolateRolloverHub gives the test empty rollover books and puts the
// process's books back afterwards.
func isolateRolloverHub(t *testing.T) {
	t.Helper()
	hub.mu.Lock()
	savedR, savedO, savedB := hub.rollovers, hub.rolloverOrder, hub.bootstraps
	hub.rollovers, hub.rolloverOrder, hub.bootstraps = map[seam.OpaqueID]*rolloverRecord{}, nil, map[seam.OpaqueID]rolloverBootstrap{}
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		hub.rollovers, hub.rolloverOrder, hub.bootstraps = savedR, savedO, savedB
		hub.mu.Unlock()
	})
}

// unreadableRolloverRecord writes a rollover fact that cannot be decoded as a
// rollover into the conversation's transcript.
func unreadableRolloverRecord(t *testing.T, files *TranscriptFiles, name string) {
	t.Helper()
	if err := files.AppendFact(context.Background(), name, factRollover, "not a rollover record"); err != nil {
		t.Fatal(err)
	}
}

func tearTranscriptTail(t *testing.T, files *TranscriptFiles, name string) {
	t.Helper()
	path, _, err := files.path(name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"kind":"fact"`); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertRolloverSuccessor(t *testing.T, s *Store, from, want seam.OpaqueID) {
	t.Helper()
	got, err := s.ReadContextSuccessor(context.Background(), from)
	if err != nil {
		t.Fatalf("successor of %s: %v", from, err)
	}
	if want == "" && got.CommandID != "" {
		t.Fatalf("successor of %s: want none, got %+v", from, got)
	}
	if want != "" && (got.Successor == nil || got.Successor.ConversationID != want) {
		t.Fatalf("successor of %s: want %s, got %+v", from, want, got)
	}
}

// Recorded links are followed as recorded: the newest of two records for one
// predecessor is used, a missing predecessor transcript or a torn tail does not
// remove a link, and links that return to an earlier conversation end a walk
// instead of failing it.
func TestRetainedRolloverFollowsRecordedLinks(t *testing.T) {
	for _, scenario := range []string{"duplicate_predecessor", "conflicting_fact", "missing_predecessor", "cycle", "torn_tail"} {
		t.Run(scenario, func(t *testing.T) {
			files, err := NewTranscriptFiles(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			a := retainedRolloverCoordinate(t, files, "a")
			b := retainedRolloverCoordinate(t, files, "b")
			c := retainedRolloverCoordinate(t, files, "c")
			retainedRolloverLink(t, files, "ab", a, b)
			switch scenario {
			case "duplicate_predecessor":
				retainedRolloverLink(t, files, "ac", a, c)
			case "conflicting_fact":
				retainedRolloverLink(t, files, "cb", c, b)
			case "missing_predecessor":
				if _, err = files.removeTranscript("a"); err != nil {
					t.Fatal(err)
				}
			case "cycle":
				retainedRolloverLink(t, files, "ba", b, a)
			case "torn_tail":
				tearTranscriptTail(t, files, "b")
			}
			isolateRolloverHub(t)
			s := &Store{log: slog.Default()}
			if err = s.rebuildCommittedRollovers(context.Background(), files); err != nil {
				t.Fatalf("%s refused the rebuild: %v", scenario, err)
			}
			switch scenario {
			case "duplicate_predecessor":
				assertRolloverSuccessor(t, s, "a", "c") // "ac" sorts after "ab" at the same time
			case "conflicting_fact":
				assertRolloverSuccessor(t, s, "a", "")
				assertRolloverSuccessor(t, s, "c", "b") // the later fact in b's transcript
			case "cycle":
				assertRolloverSuccessor(t, s, "a", "b")
				assertRolloverSuccessor(t, s, "b", "a")
				chain, err := recordedConversationPredecessors(context.Background(), "b")
				if err != nil || len(chain) != 2 || chain[0] != "b" || chain[1] != "a" {
					t.Fatalf("cyclic walk: %v %v", chain, err)
				}
			default:
				assertRolloverSuccessor(t, s, "a", "b")
			}
		})
	}
}

// A record that cannot be read leaves out that one link, and nothing else:
// startup, the other links and every lookup carry on.
func TestRetainedRolloverUnreadableRecordLeavesOnlyItsLink(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewTranscriptFiles(filepath.Join(root, "transcripts"))
	if err != nil {
		t.Fatal(err)
	}
	a := retainedRolloverCoordinate(t, files, "damage-a")
	b := retainedRolloverCoordinate(t, files, "damage-b")
	d := retainedRolloverCoordinate(t, files, "sound-d")
	e := retainedRolloverCoordinate(t, files, "sound-e")
	unreadableRolloverRecord(t, files, string(b.ConversationID))
	retainedRolloverLink(t, files, "sound-de", d, e)
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatalf("startup refused: %v", err)
	}
	assertRolloverSuccessor(t, s, a.ConversationID, "")
	assertRolloverSuccessor(t, s, d.ConversationID, e.ConversationID)
	if _, found, err := joinRolloverByPredecessor(ctx, a.ConversationID); err != nil || found {
		t.Fatalf("lookup beside the unread record: found=%v err=%v", found, err)
	}
	if _, found, err := joinRolloverCommandFor(ctx, d.ConversationID); err != nil || !found {
		t.Fatalf("sound link: found=%v err=%v", found, err)
	}
	if _, found, err := joinRolloverCommandBySource(ctx, "absent-operation"); err != nil || found {
		t.Fatalf("absent source: found=%v err=%v", found, err)
	}
	if boot, err := s.ReadContextBootstrap(ctx, b.ConversationID); err != nil || boot != "" {
		t.Fatalf("bootstrap of the unread record: %q %v", boot, err)
	}
	if prior, err := s.ReadContextPredecessor(ctx, e.ConversationID); err != nil || prior.Predecessor.ConversationID != d.ConversationID {
		t.Fatalf("predecessor of the sound link: %+v %v", prior, err)
	}
}
