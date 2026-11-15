package introspect

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

func marshalCapped(payload map[string]any, arrayFields ...string) ([]byte, bool, error) {
	reportLogOmissions(payload)
	body, err := json.Marshal(payload)
	if err != nil || utf8.RuneCount(body) <= maxLogRunes {
		return body, false, err
	}
	payload["truncated"] = true
	appendNote(payload, "Output reached the 20000 rune cap; older lines or segments were omitted.")
	for _, field := range arrayFields {
		values, ok := payload[field].([]any)
		if !ok {
			continue
		}
		for len(values) > 0 {
			if field == "lines" && payload["mode"] == "tail" {
				values = values[1:]
			} else {
				values = values[:len(values)-1]
			}
			payload[field] = values
			reportLogOmissions(payload)
			body, err = json.Marshal(payload)
			if err != nil {
				return nil, false, err
			}
			if utf8.RuneCount(body) <= maxLogRunes {
				return body, true, nil
			}
		}
	}
	body, err = json.Marshal(payload)
	if err != nil {
		return nil, false, err
	}
	if utf8.RuneCount(body) > maxLogRunes {
		return nil, false, fmt.Errorf("log response metadata exceeds the output limit")
	}
	return body, true, nil
}

// The array order differs by mode, but both modes keep the newest records.
func reportLogOmissions(payload map[string]any) {
	lines, ok := payload["lines"].([]any)
	if !ok {
		return
	}
	total, _ := payload["matches"].(int)
	if payload["mode"] == "tail" {
		total, _ = payload["total_lines"].(int)
	}
	payload["returned_lines"] = len(lines)
	if total > len(lines) {
		payload["omitted_older_lines"] = total - len(lines)
	}
}
