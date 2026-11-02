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
