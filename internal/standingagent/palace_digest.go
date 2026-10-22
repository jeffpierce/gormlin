package standingagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PalaceDefinitionDigest hashes the decoded definition, identity and election
// revision. It deliberately excludes the raw TOON encoding and its byte digest:
// equivalent encodings have one typed meaning, while BodyDigest separately
// proves the exact captured bytes. No model-binding coordinate enters this hash.
func PalaceDefinitionDigest(id seam.OpaqueID, revision uint64, body seam.StandingAgentBody) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	if revision == 0 {
		return "", &ValidationError{Reason: "elected definition requires a revision"}
	}
	if err := ValidatePalaceBody(body); err != nil {
		return "", err
	}
	raw, err := json.Marshal(struct {
		StandingAgentID seam.OpaqueID          `json:"standing_agent_id"`
		Revision        uint64                 `json:"revision"`
		Body            seam.StandingAgentBody `json:"body"`
	}{id, revision, body})
	if err != nil {
		return "", errors.Join(&ValidationError{Reason: "elected definition cannot be encoded"}, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// ValidatePalaceBody is the election gate over a decoded agent_def body. The
// reader may show an incomplete draft; election cannot invent required flags.
func ValidatePalaceBody(body seam.StandingAgentBody) error {
	if body.Name == nil || body.Enabled == nil || body.Standing == nil {
		return &ValidationError{Reason: "elected definition requires name, enabled and standing"}
	}
	if !utf8.ValidString(*body.Name) || strings.TrimSpace(*body.Name) == "" || utf8.RuneCountInString(*body.Name) > MaxDisplayNameRunes {
		return &ValidationError{Reason: "elected definition name is invalid"}
	}
	if body.Instructions != nil && (!utf8.ValidString(*body.Instructions) || len(*body.Instructions) > MaxInstructionsBytes) {
		return &ValidationError{Reason: "elected instructions are invalid"}
	}
	if body.Database != nil && (!utf8.ValidString(*body.Database) || strings.TrimSpace(*body.Database) == "" || len(*body.Database) > MaxPalaceDatabaseBytes) {
		return &ValidationError{Reason: "personal Palace database is invalid"}
	}
	for _, field := range []*string{body.Model, body.Thinking, body.ThinkingLevel, body.Effort} {
		if field != nil && !utf8.ValidString(*field) {
			return &ValidationError{Reason: "elected preference is invalid UTF-8"}
		}
	}
	if body.Fallbacks != nil {
		for _, fallback := range *body.Fallbacks {
			if !utf8.ValidString(fallback) {
				return &ValidationError{Reason: "elected fallback is invalid UTF-8"}
			}
		}
	}
	if err := validateInstructionRef(body.Persona); err != nil {
		return err
	}
	if err := validateInstructionRef(body.Role); err != nil {
		return err
	}
	return nil
}

// ValidateElectedSource is the one boundary check for a ledger row naming a
// captured Palace definition. Digests are lowercase SHA-256 hex, but the
// snapshot digest and raw body digest remain distinct fields.
func ValidateElectedSource(source seam.StandingAgentElectedSource) error {
	if err := ValidateID(source.StandingAgentID); err != nil {
		return err
	}
	if err := validateInstructionRef(&source.Reference); err != nil {
		return &ValidationError{Reason: "elected Palace snapshot reference: " + err.Error()}
	}
	if source.Revision == 0 || source.Revision > math.MaxInt64 || source.ConfigRevision == 0 || source.ConfigRevision > math.MaxInt64 ||
		!ValidDigest(source.BodyDigest) || !ValidDigest(source.DefinitionDigest) {
		return &ValidationError{Reason: "elected Palace reference is invalid"}
	}
	return nil
}

func ValidDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' && digit < 'a' || digit > 'f' {
			return false
		}
	}
	return true
}
