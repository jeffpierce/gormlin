package conversation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadRetainedAnswer exports only a completed operation's committed assistant
// text. The read snapshot closes before the caller can enter Palace storage.
func ReadRetainedAnswer(ctx context.Context, db *ledger.Ledger, endpoint seam.SurfaceEndpoint, ref seam.BrowserAnswerReference) (seam.PalaceAnswerImport, error) {
	if db == nil {
		return seam.PalaceAnswerImport{}, fmt.Errorf("retained answer authority unavailable")
	}
	tx, err := db.BeginRead(ctx)
	if err != nil {
		return seam.PalaceAnswerImport{}, err
	}
	defer tx.Close()
	return readRetainedAnswerTx(ctx, tx, endpoint, ref, transcriptFilesForLedger(db))
}

// Admission uses its existing write snapshot so source and destination cannot
// change between checking the retained answer and recording its dispatch.
func readRetainedAnswerTx(ctx context.Context, tx catalogReader, endpoint seam.SurfaceEndpoint, ref seam.BrowserAnswerReference, fileStores ...*TranscriptFiles) (seam.PalaceAnswerImport, error) {
	var out seam.PalaceAnswerImport
	if endpoint.EndpointID == "" || endpoint.Generation <= 0 || endpoint.PrincipalID == "" || ref.OperationID == "" || ref.ConversationID == "" {
		return out, fmt.Errorf("retained answer authority unavailable")
	}
	var err error
	var attached int
	err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_attachments a JOIN surface_endpoints e ON e.endpoint_id=a.endpoint_id AND e.endpoint_generation=a.endpoint_generation WHERE a.endpoint_id=? AND a.endpoint_generation=? AND a.conversation_id=? AND a.closed=0 AND e.principal_id=? AND e.host_id=? AND e.closed=0`, string(endpoint.EndpointID), endpoint.Generation, ref.ConversationID, string(endpoint.PrincipalID), string(endpoint.HostID)).Scan(&attached)
	if err != nil {
		return out, fmt.Errorf("read answer attachment: %w", err)
	}
	if attached != 1 {
		return out, fmt.Errorf("answer conversation is not attached to this principal")
	}
	var messageID string
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT m.message_id,m.content_json FROM operations o JOIN messages m ON m.message_id=o.message_id AND m.conversation_id=o.conversation_id WHERE o.operation_id=? AND o.conversation_id=? AND o.state='completed' AND m.role='assistant'`, ref.OperationID, ref.ConversationID).Scan(&messageID, &raw)
	if err != nil {
		return out, fmt.Errorf("read completed answer message: %w", err)
	}
	if len(fileStores) > 0 && fileStores[0] != nil {
		fileRef, refErr := readTranscriptRef(ctx, tx, ref.ConversationID, "message", messageID)
		if refErr != nil {
			return out, fmt.Errorf("read canonical answer reference: %w", refErr)
		}
		raw, refErr = fileStores[0].ReadEntry(ctx, ref.ConversationID, fileRef)
		if refErr != nil {
			return out, fmt.Errorf("read canonical answer body: %w", refErr)
		}
	} else if err := requireFileRefManagerWhenReferenced(ctx, tx, ref.ConversationID, "message", messageID, nil); err != nil {
		return out, err
	}
	text, err := retainedAnswerText(raw)
	if err != nil {
		return out, err
	}
	if strings.TrimSpace(text) == "" {
		return out, fmt.Errorf("completed answer has no retained text to save")
	}
	out = seam.PalaceAnswerImport{
		Source:  seam.RetainedAnswerSource{PrincipalID: string(endpoint.PrincipalID), ConversationID: ref.ConversationID, OperationID: ref.OperationID, MessageID: messageID},
		Subject: "Browser answer", Content: text, ObservedURL: ref.ObservedURL,
	}
	out.SourceKey = answerDigest([]string{"browser-answer-v1", out.Source.PrincipalID, out.Source.ConversationID, out.Source.OperationID})
	out.PayloadDigest = answerDigest([]string{messageID, out.Subject, text, out.ObservedURL})
	return out, nil
}

func answerDigest(parts []string) string {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(parts) // []string is always JSON encodable.
	digest := sha256.Sum256(bytes.TrimSuffix(encoded.Bytes(), []byte{'\n'}))
	return hex.EncodeToString(digest[:])
}

// Match transcriptCanonical.responseMessage and browserAnswerModel.answerContent:
// adjacent text joins directly; a rendered non-text segment breaks that run.
// Tool results updating a previous call do not insert a new segment.
func retainedAnswerText(raw []byte) (string, error) {
	var content struct {
		Blocks []struct {
			Type      string  `json:"type"`
			Text      *string `json:"text"`
			URI       *string `json:"uri"`
			MediaType *string `json:"media_type"`
			Filename  *string `json:"filename"`
			ToolCall  *struct {
				ID string `json:"id"`
			} `json:"tool_call"`
			ToolResult *struct {
				ID string `json:"tool_call_id"`
			} `json:"tool_result"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &content); err != nil {
		return "", fmt.Errorf("decode retained answer: %w", err)
	}
	var runs []string
	lastText := false
	tools := make(map[string]bool)
	for _, block := range content.Blocks {
		switch block.Type {
		case "text":
			if block.Text == nil {
				continue
			}
			if lastText {
				runs[len(runs)-1] += *block.Text
			} else {
				runs = append(runs, *block.Text)
			}
			lastText = true
		case "reasoning":
			if block.Text != nil {
				lastText = false
			}
		case "image":
			if block.URI != nil && *block.URI != "" && block.MediaType != nil && block.Filename != nil {
				lastText = false
			}
		case "tool_use":
			if block.ToolCall != nil && block.ToolCall.ID != "" {
				tools[block.ToolCall.ID] = true
				lastText = false
			}
		case "tool_result":
			if block.ToolResult != nil && block.ToolResult.ID != "" && !tools[block.ToolResult.ID] {
				lastText = false
			}
		}
	}
	return strings.Join(runs, "\n\n"), nil
}
