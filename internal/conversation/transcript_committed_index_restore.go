package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoreCommittedIndexFold reconstructs a writer's working fold from
// reference pages and message postings. It runs before writer lock admission
// and never opens old canonical bodies.
func restoreCommittedIndexFold(ctx context.Context, pin transcriptIndexPin) (*committedIndexFold, transcriptIndexReadReport, error) {
	var report transcriptIndexReadReport
	f := newCommittedIndexFold(pin.Metadata().Binding.Identity.ConversationID)
	f.dirty = make(map[string][]byte)
	if err := readCommittedPage(ctx, pin, "", &f.root, true, &report); err != nil {
		return nil, report, err
	}
	if f.root.Refusal.Cause != "" {
		// A refused fold never advances again, even as the index records later lines.
		return f, report, nil
	}
	candidates := make(map[string]transcriptFileLine)
	r, err := pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "message"}, func(loc transcriptIndexLocator) (bool, error) {
		var outcome seam.Outcome
		if loc.Role == "assistant" {
			if err := readCommittedPage(ctx, pin, "outcome/"+loc.EntryID, &outcome, false, &report); err != nil {
				return false, err
			}
		}
		line := committedCandidate(loc.transcriptIndexPosition, outcome)
		candidates[loc.EntryID] = line
		return true, f.fold.step(line) // candidate indexes only, no publication
	})
	addCommittedReport(&report, r)
	if err != nil {
		return nil, report, err
	}

	if f.root.Base.HeadID != "" {
		f.fold.p.heads = append(f.fold.p.heads, f.root.Base)
	}
	for g := int64(1); g <= int64(f.root.Pairs); g++ {
		var page committedIndexPair
		if err := readCommittedPage(ctx, pin, committedPairKey(g), &page, true, &report); err != nil {
			return nil, report, err
		}
		user, userFound := candidates[page.User]
		assistant, assistantFound := candidates[page.Assistant]
		if !userFound || !assistantFound || user.Role != "user" || assistant.Role != "assistant" ||
			user.ConversationGeneration != g || assistant.ConversationGeneration != g ||
			page.Head.Generation != g || page.Head.ConversationID != f.fold.conversationID {
			return nil, report, badCommittedPage(committedPairKey(g))
		}
		f.fold.seen = page.Publication
		if err := f.fold.commit(page.Head, [2]transcriptFileLine{user, assistant}); err != nil {
			return nil, report, err
		}
		f.noteOperation(user, page.Publication)
		f.noteOperation(assistant, page.Publication)
	}
	f.fold.seen = pin.Metadata().Binding.LastOrdinal
	f.fold.lastTurn = f.root.LastTurn
	return f, report, nil
}

func readCommittedPage(ctx context.Context, pin transcriptIndexPin, key string, dst any, required bool, report *transcriptIndexReadReport) error {
	raw, r, err := pin.ReadSectionPage(ctx, transcriptIndexCommittedSection, key)
	addCommittedReport(report, r)
	if err != nil && !required && missingSectionPage(err) {
		// Optional pages (an assistant outcome) are written only when they
		// carry a value, so an absent key is the normal empty case.
		return nil
	}
	if err != nil {
		return err
	}
	if len(raw) == 0 && !required {
		return nil
	}
	if len(raw) == 0 || json.Unmarshal(raw, dst) != nil {
		return badCommittedPage(key)
	}
	return nil
}

// missingSectionPage is ReadSectionPage's typed answer for a key the sidecar
// never stored, as opposed to a damaged or unreadable page.
func missingSectionPage(err error) bool {
	return sidecarCause(err) == transcriptIndexUnavailable && errors.Is(err, io.EOF)
}

func badCommittedPage(key string) error {
	return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable,
		Err: fmt.Errorf("invalid committed section page %q", key)}
}

func addCommittedReport(total *transcriptIndexReadReport, r transcriptIndexReadReport) {
	total.TranscriptBytesRead += r.TranscriptBytesRead
	total.TranscriptBytesDecoded += r.TranscriptBytesDecoded
	total.LinesDecoded += r.LinesDecoded
	total.MetadataBytesRead += r.MetadataBytesRead
	total.AnchorBytes += r.AnchorBytes
	total.SuffixBytes += r.SuffixBytes
	total.CompressedBytesRead += r.CompressedBytesRead
	total.ExpandedBytes += r.ExpandedBytes
	total.StateWait += r.StateWait
	total.StateHold += r.StateHold
	total.CommitWait += r.CommitWait
	total.CommitHold += r.CommitHold
	total.RebuildWait += r.RebuildWait
}
