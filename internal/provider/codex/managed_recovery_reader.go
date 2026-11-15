package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func readCompletedConnected(ctx context.Context, inspector *RecoveryInspector, transport Transport, observation seam.RecoveryObservation, media ...turnEmitter) (out seam.RecoveredProviderResponse) {
	out.Unsupported = []string{}
	out.Observation = inspector.inspectConnected(ctx, transport, observation)
	if !completedRecoveryTip(out.Observation) {
		out.Reason = "completed_tip_unqualified"
		return out
	}
	items, err := readRecoveryItems(ctx, transport, out.Observation.ThreadID, out.Observation.TurnID)
	if err != nil {
		out.Reason = "completed_items_unqualified"
		return out
	}
	out.Items = items
	out.Response, out.Unsupported, err = projectRecoveryItems(items, media...)
	if err != nil {
		out.Response = nil
		out.Reason = "response_projection_unqualified"
		return out
	}
	out.Observation = inspector.inspectConnected(ctx, transport, out.Observation)
	if !completedRecoveryTip(out.Observation) {
		out.Response = nil
		out.Reason = "preview_tip_changed"
		return out
	}
	if len(out.Unsupported) != 0 {
		out.Response = nil
		out.Reason = "response_items_unsupported"
		return out
	}
	if out.Response == nil || len(out.Response.Blocks) == 0 {
		out.Reason = "completed_response_empty"
		return out
	}
	body, err := json.Marshal(out.Response)
	if err != nil || len(body) > 512*1024 {
		out.Response = nil
		out.Reason = "response_preview_size_exceeded"
		return out
	}
	out.Complete, out.Reason = true, "completed_response_projected"
	return out
}

func (p *managedRecoveryProvider) ReadCompleted(ctx context.Context, attempt seam.SavedProviderAttempt, credential seam.CredentialHandle) seam.RecoveredProviderResponse {
	return p.ReadCompletedWithMedia(ctx, attempt, credential, nil)
}

func (p *managedRecoveryProvider) ReadCompletedWithMedia(ctx context.Context, attempt seam.SavedProviderAttempt, credential seam.CredentialHandle, media seam.ModelMediaStore) (out seam.RecoveredProviderResponse) {
	out.Observation = p.initialObservation()
	if !p.validCall(attempt, credential) {
		out.Reason = "managed_recovery_coordinates_mismatch"
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	transport, err := p.open(ctx, managedhome.PurposePreview)
	if err != nil {
		out.Reason = managedRecoveryOpenReason(err, "managed_preview_open_failed")
		if out.Reason != "managed_preview_open_failed" {
			out.Observation.Reason = out.Reason
		}
		return out
	}
	defer func() {
		cleanupObservation(&out.Observation, transport.Close())
		if out.Observation.Reason == "cleanup_unconfirmed" {
			out.Complete = false
			out.Response = nil
			out.Reason = "cleanup_unconfirmed"
		}
	}()
	out = readCompletedConnected(ctx, &RecoveryInspector{log: p.log}, transport, out.Observation, turnEmitter{ctx: ctx, media: media, log: p.log, binding: attempt.Authority.Binding, session: &attempt.Session})
	return out
}

func completedRecoveryTip(o seam.RecoveryObservation) bool {
	return o.Qualified && o.State == "completed" && o.CompletedAt != nil && *o.CompletedAt > 0 &&
		o.ThreadID != "" && o.TurnID != "" && o.TurnID == o.TipTurnID &&
		(o.ThreadStatus == "idle" || o.ThreadStatus == "notLoaded")
}

func readRecoveryItems(ctx context.Context, transport Transport, threadID, turnID string) ([]json.RawMessage, error) {
	items := []json.RawMessage{}
	ids, cursors := map[string]bool{}, map[string]bool{}
	cursor, bytes := "", 0
	for {
		params := map[string]any{"threadId": threadID, "turnId": turnID, "sortDirection": "asc", "limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := transport.Do(ctx, "thread/items/list", params)
		if err != nil {
			return nil, fmt.Errorf("completed_items_read_failed")
		}
		bytes += len(raw)
		if bytes > 4*1024*1024 {
			return nil, fmt.Errorf("completed_items_size_exceeded")
		}
		var page struct {
			Data *[]struct {
				TurnID string          `json:"turnId"`
				Item   json.RawMessage `json:"item"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil {
			return nil, fmt.Errorf("completed_items_page_unqualified")
		}
		for _, entry := range *page.Data {
			var item struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			}
			if entry.TurnID != turnID || json.Unmarshal(entry.Item, &item) != nil ||
				item.ID == "" || item.Type == "" || ids[item.ID] {
				return nil, fmt.Errorf("completed_item_identity_unqualified")
			}
			ids[item.ID] = true
			items = append(items, entry.Item)
			if len(items) > 4096 {
				return nil, fmt.Errorf("completed_items_count_exceeded")
			}
		}
		if page.NextCursor == nil {
			return items, nil
		}
		if *page.NextCursor == "" || cursors[*page.NextCursor] || len(*page.Data) == 0 {
			return nil, fmt.Errorf("completed_items_cursor_unqualified")
		}
		cursor = *page.NextCursor
		cursors[cursor] = true
	}
}
