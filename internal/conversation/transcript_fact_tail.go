package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"
)

// latestFact reads a fact from newest transcript lines without populating the
// parsed-state cache. Legacy root/meta values are derived from result lines in
// the same pass when no explicit fact exists.
func (f *TranscriptFiles) latestFact(ctx context.Context, conversationID, name string) (json.RawMessage, bool, error) {
	_, transcriptID, err := f.path(conversationID)
	if err != nil {
		return nil, false, err
	}
	var value json.RawMessage
	var firstAt time.Time
	var legacyOwner string
	var legacy bool
	_, err = f.scanTranscriptNewest(ctx, conversationID, transcriptID, "fact_"+name, time.Time{}, func(line transcriptFileLine, newestFirst bool) bool {
		if newestFirst || !legacy {
			firstAt, legacy = line.At, true
		}
		if line.Kind == factKinds && line.Fact == name {
			value = append(value[:0], line.Value...)
			return !newestFirst // backward scans stop at the newest exact value
		}
		if (name == factRoot || name == factMeta) && line.Kind == "result" {
			var result struct {
				StandingAgentID string `json:"standing_agent_id"`
			}
			if json.Unmarshal(line.Result, &result) == nil && result.StandingAgentID != "" {
				if newestFirst || legacyOwner == "" {
					legacyOwner = result.StandingAgentID
				}
			}
		}
		return true
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if value != nil {
		return value, true, nil
	}
	switch name {
	case factRoot:
		if legacyOwner != "" {
			value, err = json.Marshal(ConversationRoot{StandingAgentID: legacyOwner, CreatedAt: firstAt})
			return value, err == nil, err
		}
	case factMeta:
		if legacyOwner != "" {
			value, err = json.Marshal(ConversationMeta{RootID: conversationID})
			return value, err == nil, err
		}
	}
	return nil, false, nil
}
