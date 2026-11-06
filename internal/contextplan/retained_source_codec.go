package contextplan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// retainedTextWire is one excerpt's exact text: literal, or lines sharing a
// repeated suffix. The suffix form is chosen only when a round-trip check
// proves exact reconstruction and a smaller JSON representation, and it always
// carries the original text's digest.
type retainedTextWire struct {
	Text             string   `json:"text,omitempty"`
	TextSHA256       string   `json:"text_sha256,omitempty"`
	CommonLineSuffix string   `json:"common_line_suffix,omitempty"`
	Lines            []string `json:"lines,omitempty"`
	LineEndings      []string `json:"line_endings,omitempty"`
	SuffixApplied    []bool   `json:"suffix_applied,omitempty"`
}

func textDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// encodeRetainedText encodes text, with its digest on the literal form only
// when withDigest is set (the v1 wire required it).
func encodeRetainedText(text string, withDigest bool) retainedTextWire {
	full := retainedTextWire{Text: text}
	if withDigest {
		full.TextSHA256 = textDigest(text)
	}
	lines, endings := splitLinesExact(text)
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
	candidate := retainedTextWire{TextSHA256: textDigest(text), CommonLineSuffix: suffix,
		Lines: prefixes, LineEndings: endings, SuffixApplied: applied}
	rebuilt, err := restoreRetainedText(candidate, true)
	if err != nil || rebuilt != text {
		return full
	}
	fullJSON, _ := json.Marshal(full)
	candidateJSON, _ := json.Marshal(candidate)
	if len(candidateJSON) >= len(fullJSON) {
		return full
	}
	return candidate
}

// restoreRetainedText rebuilds exact text. A suffix-encoded excerpt, or any
// excerpt when requireDigest is set, must match its digest.
func restoreRetainedText(item retainedTextWire, requireDigest bool) (string, error) {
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
	if (compressed || requireDigest) && item.TextSHA256 == "" {
		return "", errors.New("retained source digest is missing")
	}
	if item.TextSHA256 != "" && textDigest(text) != item.TextSHA256 {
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
