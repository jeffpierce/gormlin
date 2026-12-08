package conversation

import "time"

// transcriptIndexFactsFold owns the catalog and boot pages of a private
// candidate cut. The writer supplies the committed fold's current head,
// first refusal, activity, and the entry IDs newly published by this line.
type transcriptIndexFactsFold struct {
	Catalog transcriptIndexCatalog
	Summary *transcriptIndexSummaryFold
	Root    transcriptIndexSummaryRoot
}

type transcriptIndexFactActivity struct {
	At        time.Time
	Count     int
	Published []string
}

// The sink snapshots each supplied value before returning. Streaming rebuild
// can coalesce summary writes and emit the final working state at checkpoint.
type transcriptIndexFactsPageWriter func(section transcriptIndexSection, key string, value any) error

func newTranscriptIndexFactsFold() *transcriptIndexFactsFold {
	return &transcriptIndexFactsFold{Summary: newTranscriptIndexSummaryFold()}
}

func (f *transcriptIndexFactsFold) apply(complete transcriptIndexCompleteLine, head *Head, refusal *transcriptIndexFoldRefusal,
	lastTurn transcriptIndexFactActivity, put transcriptIndexFactsPageWriter) error {
	previous := f.Catalog.Head
	if f.Catalog.apply(complete, head, refusal, lastTurn.At, lastTurn.Count) {
		if err := put(transcriptIndexCatalogSection, "", &f.Catalog); err != nil {
			return err
		}
		if head != nil && f.Catalog.Head != previous {
			if err := put(transcriptIndexCatalogSection, indexedHeadKey(head.Generation), head); err != nil {
				return err
			}
		}
	}
	delta, changed := indexedSummaryDelta(complete, lastTurn.Published)
	if !changed {
		return nil
	}
	f.Summary.apply(delta)
	f.Root.Through++
	if err := put(transcriptIndexSummarySection, indexedSummaryDeltaKey(f.Root.Through), delta); err != nil {
		return err
	}
	return put(transcriptIndexSummarySection, "", f.Root)
}

// checkpoint writes the two section roots and compact working state for a
// new index, completed streaming rebuild, or delta compaction. The storage
// writer may drop covered delta pages after installing this checkpoint.
func (f *transcriptIndexFactsFold) checkpoint(put transcriptIndexFactsPageWriter) error {
	f.Root.Checkpoint = f.Root.Through
	if err := put(transcriptIndexCatalogSection, "", &f.Catalog); err != nil {
		return err
	}
	if err := put(transcriptIndexSummarySection, "fold", f.Summary); err != nil {
		return err
	}
	return put(transcriptIndexSummarySection, "", f.Root)
}
