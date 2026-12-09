package conversation

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// transcriptDeliveryPages is the private, read-your-writes publication
// candidate supplied by the index writer. An absent page returns nil bytes.
// The writer installs these replacements with the other sections at one cut.
type transcriptDeliveryPages interface {
	Get(transcriptIndexSection, string) ([]byte, error)
	Put(transcriptIndexSection, string, []byte) error
}

type inboxIndexRoot struct {
	Identity, Queue, Claim, Admission, Committed transcriptIndexFoldRefusal
	Rooted, HasHead                              bool
}

type inboxIndexRef struct {
	Entry     string
	Ordinal   int
	Kind      string
	Operation seam.OpaqueID
	Boundary  seam.InboxBoundary
	Sequence  uint64
	Claim     seam.OpaqueID
}

type inboxIndexItem struct {
	Refs          []inboxIndexRef
	First, Latest string
	Arrival       inboxArrivalPosition
	Review        string
	Settled       bool
}

type inboxArrivalPosition struct {
	Ordinal  int
	Sequence int64
}

type inboxIndexPublication struct {
	Entry     string
	Ordinal   int
	Kind      string
	Operation string
}

func inboxIndexKey(kind string, id seam.OpaqueID) string {
	return kind + "/" + digestID(string(id))
}

func deliveryPage[T any](raw []byte, err error) (out T, _ error) {
	if err != nil || len(raw) == 0 {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	return out, nil
}

func writeDeliveryPage(p transcriptDeliveryPages, section transcriptIndexSection, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return p.Put(section, key, raw)
}

type inboxIndexWriter struct{ transcriptDeliveryPages }

func (w inboxIndexWriter) get(key string) ([]byte, error) {
	return w.Get(transcriptIndexInboxSection, key)
}

func (w inboxIndexWriter) put(key string, value any) error {
	return writeDeliveryPage(w.transcriptDeliveryPages, transcriptIndexInboxSection, key, value)
}

// applyInboxIndex indexes each complete line once. The committed fold calls
// publishInboxIndex with its newly committed entries after applying that line.
func applyInboxIndex(p transcriptDeliveryPages, c transcriptIndexCompleteLine) error {
	w := inboxIndexWriter{p}
	l := c.Line
	ref := inboxIndexRef{Entry: l.EntryID, Ordinal: c.Position.Ordinal, Operation: seam.OpaqueID(l.OperationID)}
	switch {
	case l.Kind == factKinds && l.Fact == factRoot:
		root, err := deliveryPage[inboxIndexRoot](w.get(""))
		if err != nil {
			return err
		}
		var fact ConversationRoot
		root.Rooted = json.Unmarshal(l.Value, &fact) == nil && fact.StandingAgentID != ""
		return w.put("", root)
	case l.Kind == factKinds && l.Fact == factInboxQueue:
		var q inboxQueueLine
		if err := json.Unmarshal(l.Value, &q); err != nil {
			// Identity extraction only depended on the envelope item_id.
			var envelope struct {
				ItemID seam.OpaqueID `json:"item_id"`
			}
			if err := json.Unmarshal(l.Value, &envelope); err != nil {
				return w.refuse(ref.Ordinal, "identity_queue")
			}
			ref.Kind = "queue"
			if err := w.addItem(envelope.ItemID, ref); err != nil {
				return err
			}
			return w.refuse(ref.Ordinal, "queue")
		}
		return w.applyQueue(q, ref)
	case l.Kind == factKinds && l.Fact == factInboxClaim:
		var claim inboxClaimFact
		if json.Unmarshal(l.Value, &claim) != nil {
			return w.refuse(ref.Ordinal, "claim")
		}
		if claim.Phase == "claim_aborted" {
			return w.put(inboxIndexKey("abort", claim.ClaimID), ref)
		}
		ref.Kind, ref.Claim = "claim", claim.ClaimID
		ref.Operation, ref.Boundary, ref.Sequence = claim.Operation, claim.Boundary, claim.Sequence
		for _, id := range claim.Items {
			if err := w.addItem(id, ref); err != nil {
				return err
			}
		}
	case l.Kind == "admission":
		var accepted struct {
			CommandID  seam.OpaqueID `json:"command_id"`
			InboxItems []struct {
				ItemID   seam.OpaqueID      `json:"item_id"`
				Boundary seam.InboxBoundary `json:"boundary"`
				Sequence uint64             `json:"sequence"`
			} `json:"inbox_items"`
		}
		if json.Unmarshal(l.Accepted, &accepted) != nil {
			return w.refuse(ref.Ordinal, "identity_admission")
		}
		// Validate the application-level admission envelope as well as
		// the minimal identity fields before interpreting absent handoffs.
		var complete seam.Accepted
		if err := json.Unmarshal(l.Accepted, &complete); err != nil {
			if err := w.refuse(ref.Ordinal, "admission"); err != nil {
				return err
			}
		}
		ref.Kind = "admission"
		if err := w.post("command", accepted.CommandID, ref); err != nil {
			return err
		}
		for _, item := range accepted.InboxItems {
			ref.Boundary, ref.Sequence = item.Boundary, item.Sequence
			if err := w.addItem(item.ItemID, ref); err != nil {
				return err
			}
		}
	case l.Kind == "message" && l.Message != nil:
		return w.applyMessage(l, ref)
	}
	return nil
}

func (w inboxIndexWriter) applyMessage(l transcriptFileLine, ref inboxIndexRef) error {
	var ids []seam.OpaqueID
	add := func(id seam.OpaqueID, source string, child *seam.InboxChildResult, ref inboxIndexRef) error {
		ids = append(ids, id)
		if err := w.addItem(id, ref); err != nil {
			return err
		}
		if err := w.post("source", seam.OpaqueID(source), ref); err != nil {
			return err
		}
		if child != nil {
			return w.post("marker", child.ResultID, ref)
		}
		return nil
	}
	ref.Kind = "message"
	for _, item := range l.Message.InboxItems {
		ref.Boundary, ref.Sequence = item.Boundary, item.Sequence
		if err := add(item.ItemID, item.SourceRef, item.ChildResult, ref); err != nil {
			return err
		}
	}
	if l.Message.WorkingTurns != nil {
		ref.Kind = "control"
		for _, turn := range l.Message.WorkingTurns.Turns {
			for _, link := range turn.ControlLinks {
				ref.Boundary, ref.Sequence = link.Boundary, turn.Sequence
				if err := add(link.InboxItemID, link.InboxSourceRef, link.InboxChildResult, ref); err != nil {
					return err
				}
			}
		}
	}
	if len(ids) > 0 {
		return w.put(inboxIndexKey("entry_items", seam.OpaqueID(l.EntryID)), ids)
	}
	return nil
}

func (w inboxIndexWriter) addItem(id seam.OpaqueID, ref inboxIndexRef) error {
	if id == "" {
		return nil
	}
	key := inboxIndexKey("item", id)
	item, err := deliveryPage[inboxIndexItem](w.get(key))
	if err != nil {
		return err
	}
	item.Refs = append(item.Refs, ref)
	if err := w.retain(id, item.Refs); err != nil {
		return err
	}
	return w.put(key, item)
}

func (w inboxIndexWriter) post(kind string, id seam.OpaqueID, ref inboxIndexRef) error {
	if id == "" {
		return nil
	}
	key := inboxIndexKey(kind, id)
	refs, err := deliveryPage[[]inboxIndexRef](w.get(key))
	if err != nil {
		return err
	}
	return w.put(key, append(refs, ref))
}

func (w inboxIndexWriter) refuse(n int, kind string) error {
	root, err := deliveryPage[inboxIndexRoot](w.get(""))
	if err != nil {
		return err
	}
	refusal := transcriptIndexFoldRefusal{Cause: transcriptIndexEvidenceUnreadable, Ordinal: n}
	first := func(dst *transcriptIndexFoldRefusal) {
		if dst.Ordinal == 0 {
			*dst = refusal
		}
	}
	switch kind {
	case "identity_queue":
		first(&root.Identity)
		first(&root.Queue)
	case "queue":
		first(&root.Queue)
	case "claim":
		first(&root.Claim)
	case "identity_admission":
		first(&root.Identity)
		first(&root.Admission)
	case "admission":
		first(&root.Admission)
	case "committed":
		first(&root.Committed)
	}
	return w.put("", root)
}

func inboxIndexCause(err error) transcriptIndexCause {
	var indexed *transcriptIndexError
	if errors.As(err, &indexed) {
		return indexed.Cause
	}
	if err != nil {
		return transcriptIndexEvidenceUnreadable
	}
	return ""
}

// The contract branch deliberately has an acquisition stub. Remove this
// construction-only fallback when the join supplies the real acquisition.
var errDeliveryIndexUnwired = errors.New("delivery index acquisition is not wired")

func deliveryIndexUnwired(err error) bool {
	return errors.Is(err, errDeliveryIndexUnwired)
}

func inboxRefusal(r transcriptIndexFoldRefusal) error {
	if r.Cause == "" {
		return nil
	}
	return &transcriptIndexError{Cause: r.Cause, Err: fmt.Errorf("inbox evidence at ordinal %d", r.Ordinal)}
}
