package conversation

import (
	"context"
	"errors"
)

// readMetaFrom reads the newest title and lineage from the catalog section.
func readMetaFrom(ctx context.Context, files *TranscriptFiles, id string) (ConversationMeta, bool, error) {
	if files == nil {
		return ConversationMeta{}, false, errors.New("conversation transcript files are not open")
	}
	var meta *ConversationMeta
	err := withIndexedFactRead(ctx, files, id, "read_meta", factMeta, 1, transcriptIndexTolerant, func(r *indexedFactRead) error {
		var catalog transcriptIndexCatalog
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		var err error
		meta, err = catalog.meta(id)
		if meta == nil {
			r.SelectedEntries = 0
		}
		return err
	})
	if err != nil || meta == nil {
		return ConversationMeta{}, false, err
	}
	return *meta, true, nil
}
