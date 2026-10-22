package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type systemBlockFingerprint struct {
	Index  int    `json:"index"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type anthropicWireContext struct {
	DecodeStatus         string
	SystemBlocks         int
	SystemTextBytes      int
	GoalPolicyInSystem   bool
	SourcePolicyInSystem bool
	RelatedGoalsInSystem bool
	HostExactSystemBlock bool
	BlockFingerprints    []systemBlockFingerprint
}

type wireRequestSection struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Bytes      int    `json:"bytes"`
	SHA256     string `json:"sha256,omitempty"`
	WireSHA256 string `json:"wire_sha256,omitempty"`
	CachePoint bool   `json:"cache_point"`
	Excluded   bool   `json:"excluded,omitempty"`
}

type wireManifestResult struct {
	Sections            []wireRequestSection `json:"sections"`
	BodySHA256          string               `json:"wire_body_sha256"`
	CachePoints         []string             `json:"cache_points,omitempty"`
	PreviousCachePoints []string             `json:"previous_cache_points,omitempty"`
	CachePointChanges   []string             `json:"cache_point_changes,omitempty"`
	FirstChange         string               `json:"first_changed_section"`
	ChangeKind          string               `json:"change_kind"`
}

type wireManifestHistory struct {
	sync.Mutex
	byOperation map[string][]wireRequestSection
	order       []string
}

var anthropicWireManifests = wireManifestHistory{byOperation: make(map[string][]wireRequestSection)}

func wireContextDigest(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func anthropicRequestSections(body []byte) []wireRequestSection {
	var wire struct {
		System   json.RawMessage   `json:"system"`
		Tools    []json.RawMessage `json:"tools"`
		Messages []struct {
			Role    string            `json:"role"`
			Content []json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &wire) != nil {
		return nil
	}
	sections := make([]wireRequestSection, 0, len(wire.Tools)+len(wire.Messages)*2+8)
	appendSection := func(name, kind string, raw, wireRaw []byte, cachePoint, exclude bool) {
		if len(sections) >= 96 {
			return
		}
		section := wireRequestSection{Name: name, Type: kind, Bytes: len(raw), CachePoint: cachePoint, Excluded: exclude}
		if !exclude && len(raw) != 0 {
			section.SHA256 = wireContextDigest(raw)
		}
		// Thinking blocks are explicitly excluded from section diagnostics. The
		// whole-body digest remains available, but an isolated wire hash would
		// still fingerprint hidden thinking material.
		if !exclude && len(wireRaw) != 0 {
			section.WireSHA256 = wireContextDigest(wireRaw)
		}
		sections = append(sections, section)
	}
	var system []struct {
		Type         string `json:"type"`
		Text         string `json:"text"`
		CacheControl *struct {
			Type string `json:"type"`
		} `json:"cache_control"`
	}
	if json.Unmarshal(wire.System, &system) == nil {
		for i, block := range system {
			appendSection(fmt.Sprintf("system[%d]", i), block.Type, []byte(block.Text), rawJSONBlock(wire.System, i), block.CacheControl != nil, false)
		}
	}
	for i, raw := range wire.Tools {
		var tool struct {
			Name         string `json:"name"`
			CacheControl *struct {
				Type string `json:"type"`
			} `json:"cache_control"`
		}
		_ = json.Unmarshal(raw, &tool)
		appendSection(fmt.Sprintf("tools[%d]:%s", i, tool.Name), "tool", withoutCacheControl(raw), raw, tool.CacheControl != nil, false)
	}
	for i, message := range wire.Messages {
		for j, raw := range message.Content {
			var block struct {
				Type         string `json:"type"`
				Text         string `json:"text"`
				Thinking     string `json:"thinking"`
				CacheControl *struct {
					Type string `json:"type"`
				} `json:"cache_control"`
			}
			_ = json.Unmarshal(raw, &block)
			name := fmt.Sprintf("messages[%d].%s[%d]", i, message.Role, j)
			hidden := block.Type == "thinking" || block.Type == "redacted_thinking"
			payload := raw
			if block.Type == "text" {
				payload = []byte(block.Text)
			}
			if block.Type != "text" {
				payload = withoutCacheControl(raw)
			}
			appendSection(name, block.Type, payload, raw, block.CacheControl != nil, hidden)
		}
	}
	return sections
}

func observeWireManifest(operation string, body []byte, sections []wireRequestSection) wireManifestResult {
	result := wireManifestResult{Sections: sections, BodySHA256: wireContextDigest(body), CachePoints: wireCachePointNames(sections), FirstChange: "baseline", ChangeKind: "baseline"}
	if operation == "" {
		result.FirstChange, result.ChangeKind = "unavailable", "unavailable"
		return result
	}
	const maxOperations = 128
	tracker := &anthropicWireManifests
	tracker.Lock()
	defer tracker.Unlock()
	previous, ok := tracker.byOperation[operation]
	if ok {
		result.PreviousCachePoints = wireCachePointNames(previous)
		limit := len(previous)
		if len(sections) < limit {
			limit = len(sections)
		}
		changed := limit
		for i := 0; i < limit; i++ {
			if !sameWireContent(sections[i], previous[i]) {
				changed = i
				break
			}
			if sections[i].CachePoint != previous[i].CachePoint {
				result.CachePointChanges = append(result.CachePointChanges, fmt.Sprintf("%s:%t>%t", sections[i].Name, previous[i].CachePoint, sections[i].CachePoint))
			}
		}
		switch {
		case changed < limit:
			result.FirstChange, result.ChangeKind = sections[changed].Name, "prefix_changed"
		case len(sections) < len(previous):
			result.FirstChange, result.ChangeKind = previous[len(sections)].Name, "prefix_shortened"
		case len(sections) > len(previous):
			result.FirstChange, result.ChangeKind = sections[len(previous)].Name, "appended"
		default:
			result.FirstChange, result.ChangeKind = "none", "unchanged"
		}
	}
	if !ok {
		tracker.order = append(tracker.order, operation)
	}
	tracker.byOperation[operation] = append([]wireRequestSection(nil), sections...)
	for len(tracker.order) > maxOperations {
		oldest := tracker.order[0]
		tracker.order = tracker.order[1:]
		delete(tracker.byOperation, oldest)
	}
	return result
}

// Inspect the returned JSON system field, not the pre-encoding block list.
// Unknown message/tool fields are skipped; no body or system text is returned.
func inspectAnthropicWireContext(req seam.DispatchRequest, body []byte) anthropicWireContext {
	facts := anthropicWireContext{DecodeStatus: "invalid_json"}
	var wire struct {
		System json.RawMessage `json:"system"`
	}
	if json.Unmarshal(body, &wire) != nil {
		return facts
	}
	if len(wire.System) == 0 || string(wire.System) == "null" {
		facts.DecodeStatus = "system_absent"
		return facts
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	var plain string
	if json.Unmarshal(wire.System, &plain) == nil {
		blocks = append(blocks, struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{Type: "text", Text: plain})
	} else if json.Unmarshal(wire.System, &blocks) != nil {
		facts.DecodeStatus = "system_shape_invalid"
		return facts
	}
	facts.DecodeStatus = "observed"
	facts.SystemBlocks = len(blocks)
	host := provider.HostContextInstructions(req)
	related := provider.RelatedGoalContextInstructions(req.RelatedGoalContext)
	for i, block := range blocks {
		if block.Type != "text" {
			continue
		}
		facts.SystemTextBytes += len(block.Text)
		facts.GoalPolicyInSystem = facts.GoalPolicyInSystem || req.GoalInstructions != "" && strings.Contains(block.Text, req.GoalInstructions)
		facts.SourcePolicyInSystem = facts.SourcePolicyInSystem || req.SourceTrustInstructions != "" && strings.Contains(block.Text, req.SourceTrustInstructions)
		facts.RelatedGoalsInSystem = facts.RelatedGoalsInSystem || related != "" && strings.Contains(block.Text, related)
		facts.HostExactSystemBlock = facts.HostExactSystemBlock || host != "" && block.Text == host
		if len(facts.BlockFingerprints) < 32 {
			facts.BlockFingerprints = append(facts.BlockFingerprints, systemBlockFingerprint{Index: i, Bytes: len(block.Text), SHA256: wireContextDigest([]byte(block.Text))})
		}
	}
	return facts
}

// ModuleEnabled is the production diagnostic handler's live selection check.
// Enabled alone deliberately cannot filter by module before record attributes.
func anthropicWireDebugEnabled(log *slog.Logger) bool {
	if log == nil {
		return false
	}
	if handler, ok := log.Handler().(interface {
		ModuleEnabled(string, slog.Level) bool
	}); ok {
		return handler.ModuleEnabled("provider.anthropic", slog.LevelDebug)
	}
	return log.Enabled(context.Background(), slog.LevelDebug)
}
