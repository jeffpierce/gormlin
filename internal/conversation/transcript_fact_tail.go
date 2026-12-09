package conversation

import (
	"context"
	"encoding/json"
)

// latestFact selects the newest explicit value. Committed heads and legacy
// root/meta synthesis come from catalog metadata at the same cut.
func (f *TranscriptFiles) latestFact(ctx context.Context, id, name string) (json.RawMessage, bool, error) {
	var value json.RawMessage
	err := withIndexedFactRead(ctx, f, id, "read_fact", name, 1, transcriptIndexTolerant, func(r *indexedFactRead) error {
		if name != factHead {
			values, _, err := r.factValues(ctx, name, 1, true)
			if err != nil {
				return err
			}
			if len(values) != 0 {
				value = values[0]
				return nil
			}
			if name != factRoot && name != factMeta {
				return nil
			}
		}
		var catalog transcriptIndexCatalog
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		var err error
		switch name {
		case factHead:
			if err := catalog.committedError(); err != nil {
				return err
			}
			if catalog.Head != nil {
				value, err = json.Marshal(catalog.Head)
			}
		case factRoot:
			if catalog.LegacyOwner != "" {
				value, err = json.Marshal(ConversationRoot{StandingAgentID: catalog.LegacyOwner, CreatedAt: catalog.FirstAt})
			}
		case factMeta:
			if catalog.LegacyOwner != "" {
				value, err = json.Marshal(ConversationMeta{RootID: id})
			}
		}
		if value == nil {
			r.SelectedEntries = 0
		}
		return err
	})
	return value, err == nil && value != nil, err
}
