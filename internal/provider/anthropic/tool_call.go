package anthropic

import "encoding/json"

// ToolCall is the completed provider tool request passed to the message loop.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Index     int             `json:"index"`
	Arguments json.RawMessage `json:"arguments"`
}
