package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Loaded inbox identities are immutable after the parsed state is published.
// They reserve retained input from earlier hosts without requiring Send now to
// take the transcript writer's lock. Current submissions are in flightMemory.
func indexLoadedInboxIdentities(state *transcriptFileState) {
	for _, line := range state.ordered {
		switch {
		case line.Kind == factKinds && line.Fact == factInboxQueue:
			var entry struct {
				ItemID seam.OpaqueID `json:"item_id"`
			}
			if err := json.Unmarshal(line.Value, &entry); err != nil {
				state.loadedInboxIdentityError = err
				return
			}
			state.noteLoadedInboxIdentity(entry.ItemID)
		case line.Kind == "message" && line.Message != nil:
			for _, item := range line.Message.InboxItems {
				state.noteLoadedInboxIdentity(item.ItemID)
			}
			if line.Message.WorkingTurns != nil {
				for _, turn := range line.Message.WorkingTurns.Turns {
					for _, link := range turn.ControlLinks {
						state.noteLoadedInboxIdentity(link.InboxItemID)
					}
				}
			}
		case line.Kind == "admission":
			var entry struct {
				InboxItems []struct {
					ItemID seam.OpaqueID `json:"item_id"`
				} `json:"inbox_items"`
			}
			if err := json.Unmarshal(line.Accepted, &entry); err != nil {
				state.loadedInboxIdentityError = err
				return
			}
			for _, item := range entry.InboxItems {
				state.noteLoadedInboxIdentity(item.ItemID)
			}
		}
	}
}

func (state *transcriptFileState) noteLoadedInboxIdentity(id seam.OpaqueID) {
	if id == "" {
		return
	}
	if state.loadedInboxIdentities == nil {
		state.loadedInboxIdentities = make(map[seam.OpaqueID]struct{})
	}
	state.loadedInboxIdentities[id] = struct{}{}
}

func (state *transcriptFileState) checkLoadedInboxIdentity(id seam.OpaqueID) error {
	if state.loadedInboxIdentityError != nil {
		return state.loadedInboxIdentityError
	}
	if _, seen := state.loadedInboxIdentities[id]; seen {
		return inboxIdentityConflict()
	}
	return nil
}

func (s *Store) checkRetainedInboxIdentity(conversation, item seam.OpaqueID) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	if err := files.checkIndexedRetainedInboxIdentity(context.Background(), string(conversation), item); !deliveryIndexUnwired(err) {
		return err
	}
	if state := files.openState(string(conversation)); state != nil {
		return state.checkLoadedInboxIdentity(item)
	}
	defer files.lockConv(string(conversation), "inbox_retained_identity")()
	state, _, _, err := files.state(string(conversation))
	if err != nil {
		return err
	}
	return state.checkLoadedInboxIdentity(item)
}

type retainedInboxCut struct {
	snapshot transcriptIndexBinding
	refusal  transcriptIndexFoldRefusal
	ids      map[seam.OpaqueID]bool
}

type retainedInboxTarget struct{ home, id string }

// Owned by the host, independently of the evictable transcript index pages.
var retainedInboxCuts sync.Map

func (f *TranscriptFiles) retainedInboxTarget(id string) retainedInboxTarget {
	home := f.placementRoot
	if home == "" {
		home = f.root
	}
	return retainedInboxTarget{home, id}
}

func (w inboxIndexWriter) retain(id seam.OpaqueID, refs []inboxIndexRef) error {
	for _, ref := range refs[:len(refs)-1] {
		if ref.Kind != "claim" {
			return nil
		}
	}
	if refs[len(refs)-1].Kind == "claim" {
		return nil
	}
	key := "retained/" + digestID(string(id))[:1]
	ids, err := deliveryPage[map[seam.OpaqueID]bool](w.get(key))
	if err != nil {
		return err
	}
	if ids == nil {
		ids = make(map[seam.OpaqueID]bool)
	}
	ids[id] = true
	return w.put(key, ids)
}

func (c *retainedInboxCut) check(item seam.OpaqueID) error {
	if err := inboxRefusal(c.refusal); err != nil {
		return err
	}
	if c.ids[item] {
		return inboxIdentityConflict()
	}
	return nil
}

func (f *TranscriptFiles) loadedIndexedInboxCut(id string) *retainedInboxCut {
	if cut, ok := retainedInboxCuts.Load(f.retainedInboxTarget(id)); ok {
		return cut.(*retainedInboxCut)
	}
	return nil
}

func readRetainedInboxCut(r *deliveryIndexRead) (*retainedInboxCut, error) {
	root, err := readInboxPage[inboxIndexRoot](r, "")
	if err != nil {
		return nil, err
	}
	cut := &retainedInboxCut{snapshot: r.pin.Metadata().Binding, refusal: root.Identity, ids: make(map[seam.OpaqueID]bool)}
	for _, shard := range "0123456789abcdef" {
		ids, err := readInboxPage[map[seam.OpaqueID]bool](r, "retained/"+string(shard))
		if err != nil {
			return nil, err
		}
		for id := range ids {
			cut.ids[id] = true
		}
	}
	r.receipt.SelectedEntries = len(cut.ids)
	return cut, nil
}

// Call on first active open (including writer readiness before the first
// append) after all metadata and the pin close qualify the initial cut.
func (f *TranscriptFiles) installRetainedInboxCut(ctx context.Context, id string, cut *retainedInboxCut) *retainedInboxCut {
	if f.quiet {
		return cut
	}
	stored, loaded := retainedInboxCuts.LoadOrStore(f.retainedInboxTarget(id), cut)
	if !loaded {
		slog.DebugContext(ctx, "conversation inbox retained identity cut", "module", "conversation",
			"conversation_id", id, "cut_ordinal", cut.snapshot.LastOrdinal, "cut_revision", cut.snapshot.Revision,
			"placement_epoch", cut.snapshot.Identity.PlacementEpoch, "retained_identities", len(cut.ids),
			"cause", string(cut.refusal.Cause))
	}
	return stored.(*retainedInboxCut)
}

func (f *TranscriptFiles) checkIndexedRetainedInboxIdentity(ctx context.Context, id string, item seam.OpaqueID) error {
	cut := f.loadedIndexedInboxCut(id)
	if cut == nil {
		// A damaged suffix cannot add a qualified identity. The original
		// view freezes only the complete lines of the initial open.
		var err error
		cut, _, err = readDeliveryIndex(ctx, f, id, "inbox_retained_identity", transcriptIndexTolerant, readRetainedInboxCut)
		if err != nil {
			return err
		}
		cut = f.installRetainedInboxCut(ctx, id, cut)
	}
	return cut.check(item)
}
