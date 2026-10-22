package standingagent

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func decodeAgentDefInstructionRef(lines []string, start int) (*seam.PalaceInstructionRef, int, error) {
	ref := &seam.PalaceInstructionRef{}
	seen := map[string]bool{}
	consumed := false
	for i := start; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "  ") {
			break
		}
		consumed = true
		if strings.HasPrefix(line, "   ") || strings.Contains(line[:2], "\t") {
			return nil, i, protocol("invalid nested object indentation")
		}
		key, raw, ok := strings.Cut(line[2:], ":")
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return nil, i, protocol("malformed instruction reference")
		}
		if seen[key] {
			return nil, i, protocol("duplicate instruction reference field " + key)
		}
		seen[key] = true
		if !strings.HasPrefix(raw, " ") {
			return nil, i, protocol("expected space after reference field delimiter")
		}
		value, err := scalar(strings.TrimPrefix(raw, " "))
		if err != nil {
			return nil, i, err
		}
		switch key {
		case "database":
			v, ok := value.(string)
			if !ok {
				return nil, i, protocol("database must be a string")
			}
			ref.Database = v
		case "memory_id":
			v, ok := value.(float64)
			if !ok || v <= 0 || v > 1<<53-1 || v != math.Trunc(v) {
				return nil, i, protocol("memory_id must be a positive integer")
			}
			ref.MemoryID = int64(v)
		case "digest":
			v, ok := value.(string)
			if !ok {
				return nil, i, protocol("digest must be a string")
			}
			ref.Digest = v
		default:
			return nil, i, protocol("unknown instruction reference field " + key)
		}
	}
	if !consumed || !seen["database"] || !seen["memory_id"] || !seen["digest"] {
		return nil, start, protocol("instruction reference requires database, memory_id, and digest")
	}
	return ref, start + countIndented(lines, start), nil
}

func countIndented(lines []string, start int) int {
	count := 0
	for i := start; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if strings.TrimSpace(line) == "" {
			count++
			continue
		}
		if !strings.HasPrefix(line, "  ") {
			break
		}
		count++
	}
	return count
}

func decodeAgentField(out *AgentDefBody, key, raw string) error {
	v, err := scalar(raw)
	if err != nil && !strings.HasPrefix(key, "fallbacks[") {
		return err
	}
	switch key {
	case "name":
		return setString(&out.Name, v)
	case "enabled":
		return setBool(&out.Enabled, v)
	case "standing":
		return setBool(&out.Standing, v)
	case "instructions":
		return setString(&out.Instructions, v)
	case "model":
		return setString(&out.Model, v)
	case "database":
		return setString(&out.Database, v)
	case "thinking":
		return setString(&out.Thinking, v)
	case "thinkingLevel":
		return setString(&out.ThinkingLevel, v)
	case "effort":
		return setString(&out.Effort, v)
	case "maxTokens":
		return setInt(&out.MaxTokens, v)
	case "contextWindow":
		return setInt(&out.ContextWindow, v)
	case "temperature":
		return setFloat(&out.Temperature, v)
	default:
		if strings.HasPrefix(key, "fallbacks[") && strings.HasSuffix(key, "]") {
			arr, err := parseArray(key, raw)
			if err == nil {
				out.Fallbacks = &arr
			}
			return err
		}
		return protocol("unknown field " + key)
	}
}

func parseArray(key, raw string) ([]string, error) {
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(key, "fallbacks["), "]"))
	if err != nil || n < 0 {
		return nil, protocol("invalid fallbacks length")
	}
	if n == 0 && raw == "" {
		return []string{}, nil
	}
	parts, err := splitArray(raw)
	if err != nil {
		return nil, err
	}
	if len(parts) != n {
		return nil, protocol("fallbacks length does not match values")
	}
	out := make([]string, 0, n)
	for _, part := range parts {
		v, err := scalar(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		s, ok := v.(string)
		if !ok {
			return nil, protocol("fallbacks values must be strings")
		}
		out = append(out, s)
	}
	return out, nil
}

func splitArray(raw string) ([]string, error) {
	var parts []string
	start, quoted, escaped := 0, false, false
	for i := 0; i < len(raw); i++ {
		switch {
		case escaped:
			escaped = false
		case quoted && raw[i] == '\\':
			escaped = true
		case raw[i] == '"':
			quoted = !quoted
		case raw[i] == ',' && !quoted:
			parts = append(parts, raw[start:i])
			start = i + 1
		}
	}
	if quoted || escaped {
		return nil, protocol("unterminated quoted fallback")
	}
	return append(parts, raw[start:]), nil
}

func scalar(raw string) (any, error) {
	if raw == "" {
		return "", nil
	}
	if raw == "true" {
		return true, nil
	}
	if raw == "false" {
		return false, nil
	}
	if raw == "null" {
		return nil, nil
	}
	if raw[0] == '"' {
		return unquoteTOON(raw)
	}
	if toonNumber.MatchString(raw) {
		n, _ := strconv.ParseFloat(raw, 64)
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, protocol("number is outside the finite range")
		}
		return n, nil
	}
	if strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "\r\n") || strings.ContainsAny(raw, ":\\\"[]{}") {
		return nil, protocol("invalid scalar")
	}
	return raw, nil
}

var toonNumber = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$`)

func unquoteTOON(raw string) (any, error) {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return nil, protocol("invalid quoted scalar")
	}
	var out strings.Builder
	for i := 1; i < len(raw)-1; i++ {
		b := raw[i]
		if b == '"' {
			return nil, protocol("unescaped quote in scalar")
		}
		if b != '\\' {
			out.WriteByte(b)
			continue
		}
		i++
		if i >= len(raw)-1 {
			return nil, protocol("unterminated scalar escape")
		}
		switch raw[i] {
		case '\\', '"':
			out.WriteByte(raw[i])
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 't':
			out.WriteByte('\t')
		case 'u':
			if i+4 >= len(raw)-1 {
				return nil, protocol("incomplete Unicode escape")
			}
			n, err := strconv.ParseUint(raw[i+1:i+5], 16, 32)
			if err != nil {
				return nil, protocol("invalid Unicode escape")
			}
			out.WriteRune(rune(n))
			i += 4
		default:
			return nil, protocol("invalid scalar escape")
		}
	}
	return out.String(), nil
}

func setString(dst **string, value any) error {
	v, ok := value.(string)
	if !ok {
		return protocol("expected string")
	}
	*dst = &v
	return nil
}
func setBool(dst **bool, value any) error {
	v, ok := value.(bool)
	if !ok {
		return protocol("expected boolean")
	}
	*dst = &v
	return nil
}
func setInt(dst **int, value any) error {
	n, ok := value.(float64)
	if !ok || n < -(1<<53-1) || n > 1<<53-1 || n < math.MinInt || n > math.MaxInt || n != math.Trunc(n) {
		return protocol("expected integer")
	}
	v := int(n)
	*dst = &v
	return nil
}
func setFloat(dst **float64, value any) error {
	v, ok := value.(float64)
	if !ok {
		return protocol("expected number")
	}
	*dst = &v
	return nil
}
func protocol(reason string) error { return &ProtocolError{Reason: fmt.Sprint(reason)} }
