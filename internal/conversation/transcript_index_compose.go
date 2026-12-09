package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type transcriptIndexFolds struct {
	committed *committedIndexFold
	history   *historyIndexFold
	facts     *transcriptIndexFactsFold
}

func restoreTranscriptIndexFolds(ctx context.Context, id string, pin transcriptIndexPin, report *transcriptIndexReadReport) (*transcriptIndexFolds, error) {
	if pin == nil {
		history := newHistoryIndexFold(id)
		history.dirty[""] = true
		return &transcriptIndexFolds{newCommittedIndexFold(id), history, newTranscriptIndexFactsFold()}, nil
	}
	committed, io, err := restoreCommittedIndexFold(ctx, pin)
	addCommittedReport(report, io)
	if err != nil {
		return nil, err
	}
	h := historyIndexRead{pin: pin, snapshot: pin.Metadata(), pages: make(map[string][]historyIndexGroup)}
	if err := h.section(ctx, "", &h.root); err != nil {
		addCommittedReport(report, h.report)
		return nil, err
	}
	history, err := restoreHistoryIndexFold(ctx, &h)
	addCommittedReport(report, h.report)
	if err != nil {
		return nil, err
	}
	r := indexedFactRead{pin: pin}
	r.TotalEntries = pin.Metadata().Binding.LastOrdinal
	var catalog transcriptIndexCatalog
	err = r.readCatalog(ctx, &catalog)
	if err != nil {
		addCommittedReport(report, r.transcriptIndexReadReport)
		return nil, err
	}
	summary, root, err := r.summaryFold(ctx)
	addCommittedReport(report, r.transcriptIndexReadReport)
	if err != nil {
		return nil, err
	}
	return &transcriptIndexFolds{committed, history, &transcriptIndexFactsFold{Catalog: catalog, Summary: summary, Root: root}}, nil
}

type transcriptIndexComposition struct {
	folds   *transcriptIndexFolds
	pages   *transcriptSidecarPages
	initial bool
}

func (c *transcriptIndexComposition) Get(section transcriptIndexSection, key string) ([]byte, error) {
	page := sidecarSectionKey(section, key)
	if raw, ok := c.pages.dirty[page]; ok {
		return raw.([]byte), nil
	}
	raw, _, err := c.pages.raw(page)
	return raw, err
}

func (c *transcriptIndexComposition) Put(section transcriptIndexSection, key string, raw []byte) error {
	c.pages.stageSections([]transcriptSidecarSectionPage{{Section: section, Version: transcriptSidecarFoldVersion, Key: key, Data: raw}})
	return nil
}

func (c *transcriptIndexComposition) put(section transcriptIndexSection, key string, value any) error {
	return writeDeliveryPage(c, section, key, value)
}

func (c *transcriptIndexComposition) apply(ctx context.Context, line transcriptIndexCompleteLine) error {
	f := c.folds
	before := f.committed.root
	if err := f.committed.Apply(ctx, line); err != nil {
		return err
	}
	after := f.committed.root
	f.history.apply(line)
	if err := applyInboxIndex(c, line); err != nil {
		return err
	}
	if err := applyDiscordIndex(c, line); err != nil {
		return err
	}
	var published []string
	if after.Pairs > before.Pairs {
		messages := f.committed.fold.p.lines
		published = []string{messages[len(messages)-2].EntryID, messages[len(messages)-1].EntryID}
	}
	if after.Head != before.Head {
		if err := publishInboxIndex(c, line, published); err != nil {
			return err
		}
	}
	if before.Refusal != after.Refusal {
		if err := (inboxIndexWriter{c}).refuse(after.Refusal.Ordinal, "committed"); err != nil {
			return err
		}
	}
	var head *Head
	if after.Head.HeadID != "" {
		head = &after.Head
	}
	var refusal *transcriptIndexFoldRefusal
	if after.Refusal.Cause != "" {
		refusal = &after.Refusal
	}
	if err := f.facts.apply(line, head, refusal,
		transcriptIndexFactActivity{At: after.LastTurn, Count: after.Pairs * 2, Published: published}, c.put); err != nil {
		return err
	}
	return c.post(line)
}

func (c *transcriptIndexComposition) post(complete transcriptIndexCompleteLine) error {
	line := complete.Line
	items, sources := make(map[string]bool), make(map[string]bool)
	if msg := line.Message; msg != nil {
		for _, item := range msg.InboxItems {
			items[string(item.ItemID)], sources[item.SourceRef] = true, true
		}
		if msg.WorkingTurns != nil {
			for _, turn := range msg.WorkingTurns.Turns {
				for _, link := range turn.ControlLinks {
					items[string(link.InboxItemID)], sources[link.InboxSourceRef] = true, true
				}
			}
		}
	}
	if line.Kind == "admission" {
		var accepted struct {
			InboxItems []seam.InboxItem `json:"inbox_items"`
		}
		if json.Unmarshal(line.Accepted, &accepted) == nil {
			for _, item := range accepted.InboxItems {
				items[string(item.ItemID)], sources[item.SourceRef] = true, true
			}
		}
	}
	switch line.Fact {
	case factInboxQueue:
		var queue inboxQueueLine
		_ = json.Unmarshal(line.Value, &queue) // The inbox fold records extraction errors.
		items[string(queue.ItemID)] = true
		if queue.Item != nil {
			sources[queue.Item.SourceRef] = true
		}
	case factInboxClaim:
		var claim inboxClaimFact
		if json.Unmarshal(line.Value, &claim) == nil {
			for _, id := range claim.Items {
				items[string(id)] = true
			}
		}
	}
	evidence := transcriptEvidenceForLine(line)
	keys := make(map[string]bool, len(evidence.Keys))
	for _, key := range evidence.Keys {
		keys[key] = true
	}
	for _, posting := range []struct {
		kind transcriptIndexPosting
		keys map[string]bool
	}{
		{transcriptIndexByInboxID, items}, {transcriptIndexByInboxSource, sources},
		{transcriptIndexByCommand, map[string]bool{evidence.Command: true}}, {transcriptIndexByEvidence, keys},
	} {
		for key := range posting.keys {
			if key != "" {
				if err := c.pages.addPosting(sidecarPostingKey(posting.kind, key), complete.Position.Ordinal); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (c *transcriptIndexComposition) finish() error {
	if c.initial {
		for _, section := range []transcriptIndexSection{transcriptIndexEntriesSection, transcriptIndexPostingsSection,
			transcriptIndexInboxSection, transcriptIndexDiscordSection, transcriptIndexEvidenceSection} {
			raw, err := c.Get(section, "")
			if err != nil {
				return err
			}
			if len(raw) == 0 {
				raw = []byte("{}")
				if section == transcriptIndexDiscordSection {
					raw = []byte("0")
				}
				if err := c.Put(section, "", raw); err != nil {
					return err
				}
			}
		}
		if err := c.folds.facts.checkpoint(c.put); err != nil {
			return err
		}
	}
	for key, page := range c.folds.committed.takePages() {
		if err := c.Put(transcriptIndexCommittedSection, key, page); err != nil {
			return err
		}
	}
	h := c.folds.history
	if err := h.writeHistoryIndexPages(func(key string, page []byte) error {
		return c.Put(historyIndexSection, key, page)
	}); err != nil {
		return err
	}
	h.historyIndexPagesPublished()
	return nil
}
