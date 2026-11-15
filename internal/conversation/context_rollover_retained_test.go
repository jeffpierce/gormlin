package conversation

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func retainedRolloverCoordinate(t *testing.T, files *TranscriptFiles, name string) seam.ConversationCoordinate {
	t.Helper()
	c := seam.ConversationCoordinate{ConversationID: seam.OpaqueID(name), StandingAgentID: "agent", HeadID: seam.OpaqueID(name + "-head")}
	ctx := context.Background()
	if err := files.AppendFact(ctx, name, factRoot, ConversationRoot{StandingAgentID: "agent"}); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(ctx, name, factHead, makeHead(name, string(c.HeadID), 0, "", time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRetainedRolloverSettlesFromArchivedPredecessor(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	parent, err := createRootWithTitleSource(ctx, "agent", "Parent", "manual")
	if err != nil {
		t.Fatal(err)
	}
	choice := liveModelChoice{effort: "high", window: "compact", revision: 7}
	if err = storeConversationChoice(ctx, parent.ConversationID, choice); err != nil {
		t.Fatal(err)
	}
	succ := seam.ConversationCoordinate{ConversationID: "successor", StandingAgentID: parent.StandingAgentID, HeadID: "successor-head"}
	fact := rolloverFact{View: seam.ContextRollover{CommandID: "link", Phase: "committed", Predecessor: parent, Successor: &succ, UpdatedAt: time.Now().UTC()}, Title: "continued", TitleSource: "manual"}
	if err = s.transcriptFiles.AppendFact(ctx, string(succ.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	if err = s.transcriptFiles.moveToArchive(string(parent.ConversationID)); err != nil {
		t.Fatal(err)
	}
	archivedPath, err := s.transcriptFiles.archivePath(string(parent.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(archivedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(archivedPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("archived predecessor changed: %v", err)
	}
	got, found, err := loadConversationChoice(ctx, succ.ConversationID)
	if err != nil || !found || got.effort != choice.effort || got.window != choice.window || got.revision != choice.revision {
		t.Fatalf("inherited archived choice: %+v found=%v err=%v", got, found, err)
	}
}

func TestRetainedRolloverHistoricalLineageAcrossArchive(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	a := retainedRolloverCoordinate(t, s.transcriptFiles, "lineage-a")
	b := retainedRolloverCoordinate(t, s.transcriptFiles, "lineage-b")
	c := retainedRolloverCoordinate(t, s.transcriptFiles, "lineage-c")
	retainedRolloverLink(t, s.transcriptFiles, "lineage-ab", a, b)
	retainedRolloverLink(t, s.transcriptFiles, "lineage-bc", b, c)
	if err = s.transcriptFiles.moveToArchive(string(b.ConversationID)); err != nil {
		t.Fatal(err)
	}
	if err = s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	lineage, err := s.ReadInboxLineageRead(ctx, a)
	if err != nil || len(lineage) != 3 || lineage[0].ConversationID != a.ConversationID || lineage[1].ConversationID != b.ConversationID || lineage[2].ConversationID != c.ConversationID {
		t.Fatalf("historical lineage=%+v err=%v", lineage, err)
	}
	if _, err = s.ResolveInboxDestinationRead(ctx, a); err == nil {
		t.Fatal("active delivery silently traversed an archived successor")
	}
}

func retainedRolloverLink(t *testing.T, files *TranscriptFiles, command string, from, to seam.ConversationCoordinate) {
	t.Helper()
	fact := rolloverFact{View: seam.ContextRollover{CommandID: seam.OpaqueID(command), Phase: "committed", Predecessor: from, Successor: &to}}
	if err := files.AppendFact(context.Background(), string(to.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
}

func TestRetainedRolloverArchivedSuccessorRebuild(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := retainedRolloverCoordinate(t, files, "a")
	b := retainedRolloverCoordinate(t, files, "b")
	c := retainedRolloverCoordinate(t, files, "c")
	retainedRolloverLink(t, files, "ab", a, b)
	retainedRolloverLink(t, files, "bc", b, c)
	if err = files.moveToArchive("b"); err != nil {
		t.Fatal(err)
	}
	hub.mu.Lock()
	savedR, savedO, savedB, savedE, savedU := hub.rollovers, hub.rolloverOrder, hub.bootstraps, hub.rolloverErrors, hub.rolloverScanErr
	pending := &rolloverRecord{view: seam.ContextRollover{CommandID: "pending", Phase: "started", Predecessor: seam.ConversationCoordinate{ConversationID: "unrelated"}}}
	hub.rollovers = map[seam.OpaqueID]*rolloverRecord{"pending": pending}
	hub.rolloverOrder = []seam.OpaqueID{"pending"}
	hub.bootstraps = map[seam.OpaqueID]rolloverBootstrap{}
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		hub.rollovers, hub.rolloverOrder, hub.bootstraps = savedR, savedO, savedB
		hub.rolloverErrors, hub.rolloverScanErr = savedE, savedU
		hub.mu.Unlock()
	})
	s := &Store{log: slog.Default()}
	if err = s.rebuildCommittedRollovers(context.Background(), files); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]seam.OpaqueID{{"a", "b"}, {"b", "c"}} {
		got, err := s.ReadContextSuccessor(context.Background(), pair[0])
		if err != nil || got.Successor == nil || got.Successor.ConversationID != pair[1] {
			t.Fatalf("successor %s: %+v %v", pair[0], got, err)
		}
	}
	hub.mu.Lock()
	gotPending := hub.rollovers["pending"]
	hub.mu.Unlock()
	if gotPending != pending {
		t.Fatal("unrelated pending intent changed")
	}
	archive, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	if found, err := archive.hasFact("b", factRollover); err != nil || !found {
		t.Fatalf("archived rollover missing: %v %v", found, err)
	}
}

func TestRetainedRolloverRejectsConflictsAndMissingOwner(t *testing.T) {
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
				path, _, pathErr := files.path("c")
				if pathErr != nil {
					t.Fatal(pathErr)
				}
				f, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if openErr != nil {
					t.Fatal(openErr)
				}
				if _, writeErr := f.WriteString(`{"kind":"fact"`); writeErr != nil {
					t.Fatal(writeErr)
				}
				if closeErr := f.Close(); closeErr != nil {
					t.Fatal(closeErr)
				}
			}
			index, _, err := readRetainedRollovers(context.Background(), files)
			if err == nil && len(index.issues) == 0 && index.unknown == nil {
				err = index.validateCoordinates(context.Background())
			}
			if err == nil && len(index.issues) == 0 && index.unknown == nil {
				t.Fatalf("%s was accepted", scenario)
			}
		})
	}
}

func TestRetainedRolloverDamageDoesNotBlockStartup(t *testing.T) {
	hub.mu.Lock()
	priorErrors, priorUnknown := hub.rolloverErrors, hub.rolloverScanErr
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		hub.rolloverErrors, hub.rolloverScanErr = priorErrors, priorUnknown
		hub.mu.Unlock()
	})
	for _, scenario := range []string{"known_missing", "unknown_torn"} {
		t.Run(scenario, func(t *testing.T) {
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
			retainedRolloverLink(t, files, "damage-ab", a, b)
			retainedRolloverLink(t, files, "sound-de", d, e)
			if scenario == "known_missing" {
				if _, err = files.removeTranscript(string(a.ConversationID)); err != nil {
					t.Fatal(err)
				}
			} else {
				path, _, pathErr := files.path(string(b.ConversationID))
				if pathErr != nil {
					t.Fatal(pathErr)
				}
				f, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if openErr != nil {
					t.Fatal(openErr)
				}
				if _, err = f.WriteString(`{"kind":"fact"`); err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			s := NewStore(h, nil)
			if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
				t.Fatalf("startup blocked: %v", err)
			}
			hub.mu.Lock()
			damaged, sound := rolloverReadIssueLocked(a.ConversationID), rolloverReadIssueLocked(d.ConversationID)
			hub.mu.Unlock()
			if damaged == nil {
				t.Fatal("damaged predecessor was treated as known")
			}
			if scenario == "known_missing" && sound != nil {
				t.Fatalf("unrelated known link unavailable: %v", sound)
			}
			if scenario == "unknown_torn" && sound == nil {
				t.Fatal("unknown predecessor did not make known link uncertain")
			}
			if _, _, err = joinRolloverByPredecessor(ctx, a.ConversationID); err == nil {
				t.Fatal("predecessor lookup hid unavailable evidence")
			}
			_, found, lookupErr := joinRolloverCommandFor(ctx, d.ConversationID)
			if scenario == "known_missing" && (lookupErr != nil || !found) {
				t.Fatalf("unrelated link: found=%v err=%v", found, lookupErr)
			}
			if scenario == "unknown_torn" && lookupErr == nil {
				t.Fatal("known link hid unknown corruption")
			}
			if _, err = joinCommittedRolloverCommands(ctx); err == nil {
				t.Fatal("global enumeration hid unavailable evidence")
			}
			if _, _, err = joinRolloverCommandBySource(ctx, "absent-operation"); err == nil {
				t.Fatal("source absence hid unavailable evidence")
			}
		})
	}
}
