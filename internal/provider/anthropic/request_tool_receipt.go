package anthropic

import (
	"encoding/json"
	"strings"
)

// wireToolsReceipt reads back the tool definitions the request body actually
// carries: how many, how many are deferred, and their names. It is the
// observation behind "which tools did this provider request send".
func wireToolsReceipt(body []byte) (total, deferred int, names string) {
	var request struct {
		Tools []struct {
			Name         string `json:"name"`
			DeferLoading bool   `json:"defer_loading"`
			Type         string `json:"type"`
		} `json:"tools"`
	}
	if json.Unmarshal(body, &request) != nil {
		return 0, 0, "unreadable"
	}
	list := make([]string, 0, len(request.Tools))
	for _, tool := range request.Tools {
		if tool.DeferLoading {
			deferred++
		}
		name := tool.Name
		if name == "" {
			name = tool.Type
		}
		list = append(list, name)
	}
	return len(request.Tools), deferred, strings.Join(list, ",")
}

// wireSectionBytes is the encoded size of the request's three sections, in the
// body's own JSON bytes: the system blocks (identity and host instructions), the
// tool definitions (those deferred are counted apart: Anthropic does not count a
// deferred definition as input) and the conversation messages. It lets the
// next-request estimate be compared with the body section by section.
func wireSectionBytes(body []byte) (system, tools, deferredTools, messages int) {
	var request struct {
		System   json.RawMessage   `json:"system"`
		Tools    []json.RawMessage `json:"tools"`
		Messages json.RawMessage   `json:"messages"`
	}
	if json.Unmarshal(body, &request) != nil {
		return 0, 0, 0, 0
	}
	for _, raw := range request.Tools {
		var tool struct {
			DeferLoading bool `json:"defer_loading"`
		}
		_ = json.Unmarshal(raw, &tool)
		if tool.DeferLoading {
			deferredTools += len(raw)
		} else {
			tools += len(raw)
		}
	}
	return len(request.System), tools, deferredTools, len(request.Messages)
}
