package standingagent

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProtocolError marks a malformed Palace agent_def wire body. It is safe to
// surface as a refusal reason; it never includes the body itself.
type ProtocolError struct{ Reason string }

func (e *ProtocolError) Error() string { return "ERR-PROTOCOL-UNQUALIFIED: " + e.Reason }

// AgentDefBody aliases the shared typed wire result. defaultModelBindingID is
// intentionally absent there: model binding was removed from this body.
type AgentDefBody = seam.StandingAgentBody

// DecodeAgentDef decodes the flat TOON object form used by Palace agent_def
// bodies. Nested persona and role objects use two-space indentation. Arrays
// use TOON's inline length header and comma delimiter.
func DecodeAgentDef(data []byte) (AgentDefBody, error) {
	var out AgentDefBody
	if !utf8.Valid(data) {
		return out, protocol("body is not valid UTF-8")
	}
	if len(data) > MaxInstructionsBytes {
		return out, protocol("body exceeds 65536 bytes")
	}
	lines := strings.Split(string(data), "\n")
	seen := map[string]bool{}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			return out, protocol("unexpected indentation or trailing content")
		}
		key, raw, ok := strings.Cut(line, ":")
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return out, protocol("malformed field at line " + strconv.Itoa(i+1))
		}
		seenKey := key
		if strings.HasPrefix(key, "fallbacks[") && strings.HasSuffix(key, "]") {
			seenKey = "fallbacks"
		}
		if seen[seenKey] {
			return out, protocol("duplicate field " + key)
		}
		seen[seenKey] = true
		if raw == "" {
			raw = ""
		} else if !strings.HasPrefix(raw, " ") {
			return out, protocol("expected space after field delimiter")
		} else {
			raw = raw[1:]
		}
		if key == "persona" || key == "role" {
			if raw != "" {
				return out, protocol(key + " must be an object")
			}
			ref, next, err := decodeAgentDefInstructionRef(lines, i+1)
			if err != nil {
				return out, err
			}
			i = next - 1
			if key == "persona" {
				out.Persona = ref
			} else {
				out.Role = ref
			}
			continue
		}
		if err := decodeAgentField(&out, key, raw); err != nil {
			return out, err
		}
	}
	if out.Name != nil && (strings.TrimSpace(*out.Name) == "" || utf8.RuneCountInString(*out.Name) > MaxDisplayNameRunes) {
		return AgentDefBody{}, &ValidationError{Reason: "display name must be nonempty and at most 128 Unicode characters"}
	}
	if out.Database != nil && (!utf8.ValidString(*out.Database) || strings.TrimSpace(*out.Database) == "" || len(*out.Database) > MaxPalaceDatabaseBytes) {
		return AgentDefBody{}, &ValidationError{Reason: "personal Palace database must be nonempty valid UTF-8 and at most 256 bytes"}
	}
	for label, ref := range map[string]*seam.PalaceInstructionRef{"persona": out.Persona, "role": out.Role} {
		if err := validateInstructionRef(ref); err != nil {
			return AgentDefBody{}, &ValidationError{Reason: label + " reference: " + err.Error()}
		}
	}
	return out, nil
}
