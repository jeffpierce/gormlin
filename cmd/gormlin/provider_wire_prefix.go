package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

type wireContentPrefix struct {
	Through string `json:"through"`
	Count   int    `json:"count"`
	SHA256  string `json:"sha256"`
}

type wireContentPrefixes struct {
	Fingerprints []wireContentPrefix
	Count        int
	FullSHA256   string
	Truncated    bool
}

// Fingerprint the cumulative content envelope in provider cache order. These
// are whole-prefix hashes, never individual thinking-block fingerprints. No
// payload is stored or logged, and cache-control placement is excluded.
func anthropicContentPrefixes(body []byte) wireContentPrefixes {
	var wire struct {
		System   []json.RawMessage `json:"system"`
		Tools    []json.RawMessage `json:"tools"`
		Messages []struct {
			Role    string            `json:"role"`
			Content []json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &wire) != nil {
		return wireContentPrefixes{}
	}
	result := wireContentPrefixes{}
	prefix := sha256.New()
	appendBlock := func(name string, raw json.RawMessage) {
		content := withoutCacheControl(raw)
		_, _ = fmt.Fprintf(prefix, "%d:%s:%d:", len(name), name, len(content))
		_, _ = prefix.Write(content)
		result.Count++
		digest := hex.EncodeToString(prefix.Sum(nil))
		result.FullSHA256 = digest
		if len(result.Fingerprints) < 96 {
			result.Fingerprints = append(result.Fingerprints, wireContentPrefix{Through: name, Count: result.Count, SHA256: digest})
		} else {
			result.Truncated = true
		}
	}
	for i, raw := range wire.Tools {
		appendBlock(fmt.Sprintf("tools[%d]", i), raw)
	}
	for i, raw := range wire.System {
		appendBlock(fmt.Sprintf("system[%d]", i), raw)
	}
	for i, message := range wire.Messages {
		for j, raw := range message.Content {
			appendBlock(fmt.Sprintf("messages[%d].%s[%d]", i, message.Role, j), raw)
		}
	}
	return result
}
