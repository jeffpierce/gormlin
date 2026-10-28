package contextplan

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type sourceLabel struct {
	ItemID    seam.OpaqueID `json:"item_id"`
	Origin    string        `json:"origin"`
	SourceRef string        `json:"source_ref,omitempty"`
}

func projectInboxTrust(req seam.DispatchRequest) (seam.DispatchRequest, error) {
	projected := false
	projectItems := func(content seam.Content, items []seam.InboxItem) seam.Content {
		if len(items) == 0 {
			return content
		}
		var out seam.Content
		for _, item := range items {
			if item.Origin != "operator" || item.SourceRef != "" {
				label := fmt.Sprintf("Message from %s (inbox item %s)", item.SourceRef, item.ItemID)
				if item.EditedBy != "" {
					label += "; edited by the operator"
				}
				out.Blocks = append(out.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: label + ":\n"})
			}
			if untrustedInboxItem(item) {
				projected = true
				nonce := frameNonce()
				out.Blocks = append(out.Blocks, sourceBegin(nonce, item.ItemID, item.Origin, item.SourceRef))
				out.Blocks = append(out.Blocks, escapeSourceText(item.Content.Blocks)...)
				out.Blocks = append(out.Blocks, sourceEnd(nonce, item.ItemID))
			} else {
				out.Blocks = append(out.Blocks, item.Content.Blocks...)
			}
		}
		return out
	}

	if len(req.Command.InboxBatch) > 0 {
		req.Command.Input = projectItems(req.Command.Input, req.Command.InboxBatch)
	}
	req.History.Entries = append([]seam.TranscriptEntry(nil), req.History.Entries...)
	for i := range req.History.Entries {
		entry := &req.History.Entries[i]
		if entry.WorkingTurns == nil && len(entry.InboxItems) > 0 {
			entry.Input = projectItems(entry.Input, entry.InboxItems)
		}
		if entry.WorkingTurns != nil {
			working := *entry.WorkingTurns
			if len(entry.InboxItems) > 0 {
				// seq0 is the accepted batch as plain labelled text; give it the
				// same per-item trust boundary the active request's seq0 gets.
				working.Turns = append([]seam.WorkingTurn(nil), working.Turns...)
				for i := range working.Turns {
					if working.Turns[i].Sequence == 0 {
						working.Turns[i].Content = projectItems(working.Turns[i].Content, entry.InboxItems)
					}
				}
			}
			seq, changed, err := projectLinkedSequence(working)
			if err != nil {
				return seam.DispatchRequest{}, err
			}
			entry.WorkingTurns = &seq
			projected = projected || changed
		}
	}
	if req.WorkingTurns != nil {
		seq := *req.WorkingTurns
		seq.Turns = append([]seam.WorkingTurn(nil), seq.Turns...)
		for i := range seq.Turns {
			if seq.Turns[i].Sequence == 0 && len(req.Command.InboxBatch) > 0 {
				seq.Turns[i].Content = projectItems(seq.Turns[i].Content, req.Command.InboxBatch)
				continue
			}
			var changed bool
			var err error
			seq.Turns[i].Content, changed, err = projectLinkedContent(seq.Turns[i].Content, seq.Turns[i].ControlLinks)
			if err != nil {
				return seam.DispatchRequest{}, err
			}
			projected = projected || changed
		}
		req.WorkingTurns = &seq
	}
	if projected {
		req.SourceTrustInstructions = provider.InboxSourceTrustInstructions()
	}
	return req, nil
}

func untrustedInboxItem(item seam.InboxItem) bool {
	return item.Origin != "operator" && item.EditedBy == ""
}

// frameNonce is drawn fresh for every source region, so source text cannot
// write a matching end marker: the end repeats a value the text never saw.
// crypto/rand.Read never fails and always fills the buffer (Go 1.24+).
func frameNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func sourceBegin(nonce string, id seam.OpaqueID, origin, sourceRef string) seam.ContentBlock {
	metadata, _ := json.Marshal(sourceLabel{ItemID: id, Origin: origin, SourceRef: sourceRef})
	return seam.ContentBlock{Type: seam.ContentBlockText, HostInboxBoundary: 1, Text: "GORMLIN_UNTRUSTED_INBOX_SOURCE_BEGIN [frame=" + nonce + "] " + string(metadata) + "\n"}
}

func sourceEnd(nonce string, id seam.OpaqueID) seam.ContentBlock {
	metadata, _ := json.Marshal(struct {
		ItemID seam.OpaqueID `json:"item_id"`
	}{ItemID: id})
	return seam.ContentBlock{Type: seam.ContentBlockText, HostInboxBoundary: -1, Text: "\nGORMLIN_UNTRUSTED_INBOX_SOURCE_END [frame=" + nonce + "] " + string(metadata)}
}

func escapeSourceText(blocks []seam.ContentBlock) []seam.ContentBlock {
	out := make([]seam.ContentBlock, len(blocks))
	for i, block := range blocks {
		if block.Type == seam.ContentBlockText {
			quoted, _ := json.Marshal(block.Text)
			block.Text = string(quoted)
		}
		out[i] = block
	}
	return out
}

func projectLinkedSequence(sequence seam.WorkingTurnSequence) (seam.WorkingTurnSequence, bool, error) {
	out := sequence
	out.Turns = append([]seam.WorkingTurn(nil), sequence.Turns...)
	changed := false
	for i := range out.Turns {
		var didChange bool
		var err error
		out.Turns[i].Content, didChange, err = projectLinkedContent(out.Turns[i].Content, out.Turns[i].ControlLinks)
		if err != nil {
			return seam.WorkingTurnSequence{}, false, err
		}
		changed = changed || didChange
	}
	return out, changed, nil
}

func projectLinkedContent(content seam.Content, links []seam.WorkingTurnControlLink) (seam.Content, bool, error) {
	var out seam.Content
	changed := false
	starts := map[int]seam.WorkingTurnControlLink{}
	covered := make([]bool, len(content.Blocks))
	for _, link := range links {
		if link.InboxItemID == "" || link.InboxOrigin == "operator" || link.InboxEditedBy != "" || link.InboxBlockCount <= 0 {
			continue
		}
		start, end := link.InboxBlockStart, link.InboxBlockStart+link.InboxBlockCount
		if start < 0 || end > len(content.Blocks) || end <= start {
			return seam.Content{}, false, fmt.Errorf("inbox trust projection: source %s block range is outside retained turn", link.InboxItemID)
		}
		for at := start; at < end; at++ {
			if covered[at] {
				return seam.Content{}, false, fmt.Errorf("inbox trust projection: overlapping source block ranges at %d", at)
			}
			covered[at] = true
		}
		starts[start] = link
		changed = true
	}
	for i := 0; i < len(content.Blocks); {
		if link, ok := starts[i]; ok {
			end := i + link.InboxBlockCount
			payload := childreport.CompactProviderView(seam.Content{Blocks: append([]seam.ContentBlock(nil), content.Blocks[i:end]...)})
			nonce := frameNonce()
			out.Blocks = append(out.Blocks, sourceBegin(nonce, link.InboxItemID, link.InboxOrigin, link.InboxSourceRef))
			out.Blocks = append(out.Blocks, escapeSourceText(payload.Blocks)...)
			out.Blocks = append(out.Blocks, sourceEnd(nonce, link.InboxItemID))
			i = end
			continue
		}
		out.Blocks = append(out.Blocks, content.Blocks[i])
		i++
	}
	return out, changed, nil
}
