package askuser

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxExactEffectBytes bounds the complete, rendered text of one approval.
const MaxExactEffectBytes = 128 << 10

// WaitExact is a host-only question. No free-form input, durable rule or
// approval can come out of this question through the LAN viewer.
func (s *Service) WaitExact(ctx context.Context, id Identity, title, details string) (Reply, error) {
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	if id.ConversationID == "" || id.OperationID == "" || id.ToolCallID == "" {
		return Reply{}, fmt.Errorf("ERR-EXACT-APPROVAL-IDENTITY: This action is missing its original request identity. It was not run.")
	}
	if details == "" || len(details) > MaxExactEffectBytes || !utf8.ValidString(details) {
		return Reply{}, fmt.Errorf("ERR-EXACT-APPROVAL-DISPLAY: The complete action could not be shown for approval. It was not run.")
	}
	key, _ := json.Marshal(id) // strings on a trusted host-stamped identity
	q := Question{ID: seam.NewOpaqueID(), ConversationID: id.ConversationID, OperationID: id.OperationID,
		ToolCallID: id.ToolCallID, Question: title, ExactEffect: details, Secret: true,
		Options: []Option{{Label: "Approve this action"}, {Label: "Deny"}}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	return s.park(ctx, fmt.Sprintf("exact:%x", sha256.Sum256(key)), q, nil, true)
}
