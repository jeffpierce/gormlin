package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func migrateTranscriptSnapshot(ctx context.Context, target, snapshot *ledger.Ledger, files *TranscriptFiles) ([2]int64, string, error) {
	var counts [2]int64
	read, err := snapshot.BeginRead(ctx)
	if err != nil {
		return counts, "", err
	}
	rows, err := read.Query(ctx, `SELECT conversation_id FROM conversations ORDER BY conversation_id`)
	if err != nil {
		_ = read.Close()
		return counts, "", err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			_ = read.Close()
			return counts, "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		_ = read.Close()
		return counts, "", err
	}
	_ = rows.Close()
	_ = read.Close()
	var links []string
	for _, id := range ids {
		transcript, err := LoadTranscript(ctx, snapshot, id)
		if err != nil {
			var missing *NotFoundError
			if errors.As(err, &missing) {
				continue
			}
			return counts, "", err
		}
		for _, message := range transcript.Messages {
			stored, ref, err := files.AppendMessage(ctx, message, message.Generation, message.Role, message.OperationID)
			if err != nil {
				return counts, "", err
			}
			if stored.MessageID != message.MessageID {
				return counts, "", errors.New("transcript migration changed a message identity")
			}
			if err := recordMigratedRef(ctx, target, message.ConversationID, "message", message.MessageID, message.Generation, ref); err != nil {
				return counts, "", err
			}
			counts[0]++
			links = append(links, "message\x00"+id+"\x00"+message.MessageID+"\x00"+ref.Digest)
		}
		results, err := snapshotResults(ctx, snapshot, id)
		if err != nil {
			return counts, "", err
		}
		for _, item := range results {
			var result seam.Result
			if err := json.Unmarshal(item.payload, &result); err != nil {
				return counts, "", fmt.Errorf("decode terminal result %s: %w", item.operation, err)
			}
			var keyframe *string
			var appends []seam.HostPromptAppend
			for _, message := range transcript.Messages {
				if message.OperationID == item.operation && message.Role == "assistant" {
					keyframe, appends = message.SentKeyframe, message.HostPromptAppends
					break
				}
			}
			ref, err := files.AppendResult(ctx, id, item.operation, int64(result.ConversationGeneration), digestID(string(item.payload)), item.payload, keyframe, appends)
			if err != nil {
				return counts, "", err
			}
			if err := recordMigratedRef(ctx, target, id, "result", item.operation, int64(result.ConversationGeneration), ref); err != nil {
				return counts, "", err
			}
			counts[1]++
			links = append(links, "result\x00"+id+"\x00"+item.operation+"\x00"+ref.Digest)
		}
	}
	sort.Strings(links)
	sum := sha256.Sum256([]byte(strings.Join(links, "\n")))
	return counts, hex.EncodeToString(sum[:]), nil
}

type migrationFrame struct {
	operation string
	payload   []byte
}

func snapshotResults(ctx context.Context, l *ledger.Ledger, conversationID string) ([]migrationFrame, error) {
	read, err := l.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer read.Close()
	rows, err := read.Query(ctx, `SELECT operation_id,payload_json FROM conversation_frames WHERE conversation_id=? AND event_key='result' AND schema_version=? ORDER BY conversation_sequence`, conversationID, seam.SchemaResult)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var frames []migrationFrame
	for rows.Next() {
		var item migrationFrame
		if err := rows.Scan(&item.operation, &item.payload); err != nil {
			return nil, err
		}
		frames = append(frames, item)
	}
	return frames, rows.Err()
}

func recordMigratedRef(ctx context.Context, l *ledger.Ledger, conversationID, kind, recordID string, generation int64, ref TranscriptFileRef) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeTranscriptRefTx(ctx, tx, conversationID, kind, recordID, generation, ref); err != nil {
		return err
	}
	return tx.Commit()
}
