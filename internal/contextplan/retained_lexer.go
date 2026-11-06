package contextplan

import (
	"strings"
	"unicode"
)

// The retained-text lexer decides which source text is exact data the host
// carries verbatim and which is prose the summarizer may rewrite. It reads a
// text once, line by line, and emits typed tokens in order:
//
//	fenced block  a line opening with ``` or ~~~ (3 or more), through the line
//	              that closes it with at least as many of that character, or
//	              the end of the text. One token, however many lines.
//	table row     a line whose trimmed text starts with | and holds 2 or more |.
//	record        "key: value" at line start (after an optional - * + bullet):
//	              a quoted key or 1-4 key words, a colon, whitespace, and a
//	              value holding an exact word below. The line is one token.
//	inline code   a backtick run through the same-length run on its line. A
//	              ⟦…⟧ placeholder lookalike is inline code, so source text can
//	              never pose as a host reference.
//	word          a whitespace-delimited run without its edge punctuation:
//	  URL         letters (then letters, digits, + . -) and ://
//	  record      key=value: an identifier (optionally - or --), =, a value
//	  path        a / or \ with a root (/ ~/ ./ ../ \\ X:\ X:/), 2 or more
//	              separators, or a .ext last segment
//	  version     v1.2 or 1.2.3, optionally with -pre or +build
//	  number      digits with _ or , groups, a fraction, an exponent, or 0x hex,
//	              optionally followed by % or a unit of up to 3 letters
//	  hash/id     any other word holding a digit (hashes, ids, dates, times)
//	  prose word  everything else
//
// A punctuation-only word emits nothing. Every token but a prose word is exact.
// exactSpans joins exact tokens into the units the host retains.
type tokenKind uint8

const (
	tokProse tokenKind = iota
	tokFence
	tokTable
	tokRecord
	tokCode
	tokURL
	tokPath
	tokVersion
	tokNumber
	tokID
)

type token struct {
	kind       tokenKind
	start, end int
}

func lexRetainedText(text string) []token {
	var toks []token
	for lineStart := 0; lineStart < len(text); {
		lineEnd, content := lineBounds(text, lineStart)
		line := text[lineStart:content]
		trimmed := strings.TrimSpace(line)
		first := lineStart + len(line) - len(strings.TrimLeft(line, " \t"))
		if marker := fenceMarker(trimmed); marker != "" {
			end, next := fenceEnd(text, lineEnd, content, marker)
			toks = append(toks, token{tokFence, first, end})
			lineStart = next
			continue
		}
		switch end, isRecord := recordLine(text, first, content); {
		case strings.HasPrefix(trimmed, "|") && strings.Count(trimmed, "|") >= 2:
			toks = append(toks, token{tokTable, first, first + len(trimmed)})
		case isRecord:
			toks = append(toks, token{tokRecord, first, end})
		default:
			toks = lexWords(text, first, content, toks)
		}
		lineStart = lineEnd + 1
	}
	return toks
}

// lineBounds returns the index of the line's newline (or the text's end) and
// the end of its content without a trailing carriage return.
func lineBounds(text string, start int) (lineEnd, content int) {
	lineEnd = len(text)
	if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
		lineEnd = start + i
	}
	content = lineEnd
	if content > start && text[content-1] == '\r' {
		content--
	}
	return lineEnd, content
}

func fenceMarker(trimmed string) string {
	if !strings.HasPrefix(trimmed, "```") && !strings.HasPrefix(trimmed, "~~~") {
		return ""
	}
	n := len(trimmed) - len(strings.TrimLeft(trimmed, trimmed[:1]))
	return trimmed[:n]
}

// fenceEnd finds the closing fence line after the opening line ending at
// openEnd. It returns the end of the block and where the next line starts.
func fenceEnd(text string, openEnd, openContent int, marker string) (end, next int) {
	end = openContent
	for lineStart := openEnd + 1; lineStart < len(text); {
		lineEnd, content := lineBounds(text, lineStart)
		trimmed := strings.TrimSpace(text[lineStart:content])
		if trimmed != "" {
			end = content
		}
		if strings.HasPrefix(trimmed, marker) && strings.Trim(trimmed, marker[:1]) == "" {
			return content, lineEnd + 1
		}
		lineStart = lineEnd + 1
	}
	return end, len(text)
}

// recordLine reports a "key: value" line starting at first whose value holds
// an exact word, and the end of its trimmed content.
func recordLine(text string, first, content int) (int, bool) {
	i := first
	if i+1 < content && strings.IndexByte("-*+", text[i]) >= 0 && (text[i+1] == ' ' || text[i+1] == '\t') {
		i += 2
	}
	keyEnd := recordKeyEnd(text, i, content)
	if keyEnd < 0 || keyEnd+1 >= content || text[keyEnd] != ':' || (text[keyEnd+1] != ' ' && text[keyEnd+1] != '\t') {
		return 0, false
	}
	for _, t := range lexWords(text, keyEnd+1, content, nil) {
		if t.kind != tokProse {
			return first + len(strings.TrimRight(text[first:content], " \t")), true
		}
	}
	return 0, false
}

// recordKeyEnd returns the index just past a quoted key or 1-4 key words, or -1.
func recordKeyEnd(text string, i, content int) int {
	if i < content && text[i] == '"' {
		if j := strings.IndexByte(text[i+1:content], '"'); j > 0 {
			return i + j + 2
		}
		return -1
	}
	words, j := 0, i
	for words < 4 && j < content && isKeyByte(text[j]) {
		for j < content && isKeyByte(text[j]) {
			j++
		}
		words++
		if j+1 < content && text[j] == ' ' && isKeyByte(text[j+1]) {
			j++
		}
	}
	if words == 0 {
		return -1
	}
	return j
}

func isKeyByte(c byte) bool {
	return c == '_' || c == '.' || c == '-' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

const placeholderOpen, placeholderClose = "⟦", "⟧"

// lexWords appends the inline code spans and classified words in text[i:end].
func lexWords(text string, i, end int, toks []token) []token {
	for i < end {
		switch c := text[i]; {
		case c == ' ' || c == '\t':
			i++
		case c == '`':
			run := len(text[i:end]) - len(strings.TrimLeft(text[i:end], "`"))
			if close := strings.Index(text[i+run:end], text[i:i+run]); close >= 0 {
				toks = append(toks, token{tokCode, i, i + run + close + run})
				i += run + close + run
			} else {
				i += run
			}
		case strings.HasPrefix(text[i:end], placeholderOpen) && strings.Contains(text[i:end], placeholderClose):
			close := i + strings.Index(text[i:end], placeholderClose) + len(placeholderClose)
			toks = append(toks, token{tokCode, i, close})
			i = close
		default:
			j := i + 1
			for j < end && text[j] != ' ' && text[j] != '\t' && text[j] != '`' && !strings.HasPrefix(text[j:end], placeholderOpen) {
				j++
			}
			start, stop := i+len(text[i:j])-len(strings.TrimLeft(text[i:j], "([{<\"'")), j
			for stop > start && strings.IndexByte(")]}>\"'.,;:!?", text[stop-1]) >= 0 {
				stop--
			}
			if start < stop && strings.ContainsFunc(text[start:stop], isWordRune) {
				toks = append(toks, token{classifyWord(text[start:stop]), start, stop})
			}
			i = j
		}
	}
	return toks
}

// isWordRune marks a word that is more than punctuation.
func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
