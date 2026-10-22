package contextplan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

type retainedEnvelope struct {
	Format    string                  `json:"format"`
	Narrative string                  `json:"narrative"`
	Retained  []RetainedSourceExcerpt `json:"retained_source_data"`
}

type retainedExcerptWire struct {
	Source           string   `json:"source"`
	Text             string   `json:"text,omitempty"`
	TextSHA256       string   `json:"text_sha256"`
	CommonLineSuffix string   `json:"common_line_suffix,omitempty"`
	Lines            []string `json:"lines,omitempty"`
	LineEndings      []string `json:"line_endings,omitempty"`
	SuffixApplied    []bool   `json:"suffix_applied,omitempty"`
}

// SealRetainedSummary keeps exact host excerpts outside the generated prose.
// Repeated line suffixes are encoded only when a round-trip check proves both
// exact reconstruction and a smaller JSON representation.
func SealRetainedSummary(narrative string, retained []RetainedSourceExcerpt) (string, error) {
	if retained == nil {
		retained = []RetainedSourceExcerpt{}
	}
	wire := make([]retainedExcerptWire, 0, len(retained))
	for _, item := range retained {
		if item.Source == "" || item.Text == "" {
			return "", errors.New("retained source is missing its coordinate or text")
		}
		wire = append(wire, encodeRetainedExcerpt(item))
	}
	body, err := json.Marshal(struct {
		Format    string                `json:"format"`
		Narrative string                `json:"narrative"`
		Retained  []retainedExcerptWire `json:"retained_source_data"`
	}{retainedEnvelopeFormat, narrative, wire})
	if err != nil {
		return "", errors.New("could not encode retained summary")
	}
	if len(body) > retainedEnvelopeLimit {
		return "", fmt.Errorf("retained summary envelope exceeds %d bytes", retainedEnvelopeLimit)
	}
	return string(body), nil
}

func encodeRetainedExcerpt(item RetainedSourceExcerpt) retainedExcerptWire {
	sum := sha256.Sum256([]byte(item.Text))
	full := retainedExcerptWire{Source: item.Source, Text: item.Text, TextSHA256: hex.EncodeToString(sum[:])}
	lines, endings := splitLinesExact(item.Text)
	suffix, count := bestRepeatedSuffix(lines)
	if suffix == "" || count < 2 {
		return full
	}
	prefixes := make([]string, len(lines))
	applied := make([]bool, len(lines))
	for i, line := range lines {
		if line != "" && strings.HasSuffix(line, suffix) {
			prefixes[i] = strings.TrimSuffix(line, suffix)
			applied[i] = true
		} else {
			prefixes[i] = line
		}
	}
	candidate := retainedExcerptWire{Source: item.Source, TextSHA256: full.TextSHA256, CommonLineSuffix: suffix,
		Lines: prefixes, LineEndings: endings, SuffixApplied: applied}
	rebuilt, err := restoreRetainedExcerpt(candidate)
	if err != nil || rebuilt != item.Text {
		return full
	}
	fullJSON, _ := json.Marshal(full)
	candidateJSON, _ := json.Marshal(candidate)
	if len(candidateJSON) >= len(fullJSON) {
		return full
	}
	return candidate
}

func decodeRetainedEnvelope(text string) (retainedEnvelope, error) {
	var raw struct {
		Format    string                `json:"format"`
		Narrative string                `json:"narrative"`
		Retained  []retainedExcerptWire `json:"retained_source_data"`
	}
	decoder := json.NewDecoder(bytes.NewBufferString(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil || raw.Format != retainedEnvelopeFormat || raw.Retained == nil || len(text) > retainedEnvelopeLimit {
		return retainedEnvelope{}, errors.New("host-marked retained summary envelope is invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return retainedEnvelope{}, errors.New("host-marked retained summary envelope has trailing data")
	}
	out := retainedEnvelope{Format: raw.Format, Narrative: raw.Narrative, Retained: make([]RetainedSourceExcerpt, 0, len(raw.Retained))}
	for _, item := range raw.Retained {
		text, err := restoreRetainedExcerpt(item)
		if err != nil || item.Source == "" {
			return retainedEnvelope{}, errors.New("host-marked retained summary has an invalid source excerpt")
		}
		out.Retained = append(out.Retained, RetainedSourceExcerpt{Source: item.Source, Text: text})
	}
	return out, nil
}

func restoreRetainedExcerpt(item retainedExcerptWire) (string, error) {
	var text string
	compressed := item.CommonLineSuffix != "" || item.Lines != nil || item.LineEndings != nil || item.SuffixApplied != nil
	if !compressed {
		text = item.Text
	} else {
		if item.Text != "" || item.CommonLineSuffix == "" || len(item.Lines) < 2 || len(item.Lines) != len(item.LineEndings) || len(item.Lines) != len(item.SuffixApplied) {
			return "", errors.New("invalid repeated-suffix encoding")
		}
		count := 0
		var b strings.Builder
		for i, line := range item.Lines {
			if item.SuffixApplied[i] {
				if line+item.CommonLineSuffix == "" {
					return "", errors.New("empty repeated-suffix line")
				}
				line += item.CommonLineSuffix
				count++
			}
			if ending := item.LineEndings[i]; ending != "" && ending != "\n" && ending != "\r\n" {
				return "", errors.New("invalid retained line ending")
			}
			b.WriteString(line)
			b.WriteString(item.LineEndings[i])
		}
		if count < 2 {
			return "", errors.New("repeated suffix was not shared by multiple lines")
		}
		text = b.String()
	}
	sum := sha256.Sum256([]byte(text))
	if item.TextSHA256 == "" || hex.EncodeToString(sum[:]) != item.TextSHA256 {
		return "", errors.New("retained source digest mismatch")
	}
	return text, nil
}

func splitLinesExact(text string) ([]string, []string) {
	var lines, endings []string
	for start := 0; start < len(text); {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			lines = append(lines, text[start:])
			endings = append(endings, "")
			break
		}
		end += start
		contentEnd := end
		ending := "\n"
		if contentEnd > start && text[contentEnd-1] == '\r' {
			contentEnd--
			ending = "\r\n"
		}
		lines = append(lines, text[start:contentEnd])
		endings = append(endings, ending)
		start = end + 1
	}
	return lines, endings
}

type suffixNode struct {
	children map[rune]*suffixNode
	count    int
}

const maxSuffixLineRunes = 4096

func bestRepeatedSuffix(lines []string) (string, int) {
	root := &suffixNode{children: make(map[rune]*suffixNode)}
	for _, line := range lines {
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > maxSuffixLineRunes {
			return "", 0
		}
		node := root
		for i := len(runes) - 1; i >= 0; i-- {
			next := node.children[runes[i]]
			if next == nil {
				next = &suffixNode{children: make(map[rune]*suffixNode)}
				node.children[runes[i]] = next
			}
			node = next
			node.count++
		}
	}
	best := ""
	bestCount := 0
	var visit func(*suffixNode, []rune)
	visit = func(node *suffixNode, reversed []rune) {
		if node.count >= 2 {
			candidateRunes := make([]rune, len(reversed))
			for i := range reversed {
				candidateRunes[len(reversed)-1-i] = reversed[i]
			}
			candidate := string(candidateRunes)
			candidateScore := len(reversed) * (node.count - 1)
			bestScore := len([]rune(best)) * (bestCount - 1)
			if candidateScore > bestScore || (candidateScore == bestScore && candidate < best) {
				best = candidate
				bestCount = node.count
			}
		}
		children := make([]rune, 0, len(node.children))
		for r := range node.children {
			children = append(children, r)
		}
		sort.Slice(children, func(i, j int) bool { return children[i] < children[j] })
		for _, r := range children {
			child := node.children[r]
			visit(child, append(reversed, r))
		}
	}
	visit(root, nil)
	return best, bestCount
}
