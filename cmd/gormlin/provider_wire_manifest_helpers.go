package main

import "encoding/json"

func sameWireContent(a, b wireRequestSection) bool {
	return a.Name == b.Name && a.Type == b.Type && a.Bytes == b.Bytes && a.SHA256 == b.SHA256 && a.Excluded == b.Excluded
}

func wireCachePointNames(sections []wireRequestSection) []string {
	var names []string
	for _, section := range sections {
		if section.CachePoint {
			names = append(names, section.Name)
		}
	}
	return names
}

func withoutCacheControl(raw []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	delete(fields, "cache_control")
	content, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return content
}

func rawJSONBlock(blocks json.RawMessage, index int) []byte {
	var raw []json.RawMessage
	if json.Unmarshal(blocks, &raw) != nil || index < 0 || index >= len(raw) {
		return nil
	}
	return raw[index]
}
