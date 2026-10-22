package standingagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	MaxDefinitions         = 128
	MaxIDBytes             = 128
	MaxDisplayNameRunes    = 128
	MaxInstructionsBytes   = 65536
	MaxPalaceDatabaseBytes = 256
)

type ValidationError struct{ Reason string }

func (e *ValidationError) Error() string {
	if e == nil || e.Reason == "" {
		return "standing-agent definition is invalid"
	}
	return "standing-agent definition is invalid: " + e.Reason
}

func ValidateReferences(refs map[string]uint64) error {
	if len(refs) > MaxDefinitions {
		return &ValidationError{Reason: fmt.Sprintf("at most %d definitions may be configured", MaxDefinitions)}
	}
	for id, revision := range refs {
		if err := validateID(seam.OpaqueID(id)); err != nil {
			return err
		}
		if revision == 0 {
			return &ValidationError{Reason: "definition revisions must be positive"}
		}
	}
	return nil
}

func ValidateDefinition(def seam.StandingAgentDefinition, bindings map[seam.OpaqueID]struct{}) error {
	if err := validateID(def.StandingAgentID); err != nil {
		return err
	}
	if def.Revision == 0 {
		return &ValidationError{Reason: "revision must be positive"}
	}
	if !utf8.ValidString(def.DisplayName) || strings.TrimSpace(def.DisplayName) == "" {
		return &ValidationError{Reason: "display name must be nonempty valid UTF-8"}
	}
	if utf8.RuneCountInString(def.DisplayName) > MaxDisplayNameRunes {
		return &ValidationError{Reason: fmt.Sprintf("display name exceeds %d Unicode characters", MaxDisplayNameRunes)}
	}
	if !utf8.ValidString(def.Instructions) || len(def.Instructions) > MaxInstructionsBytes {
		return &ValidationError{Reason: fmt.Sprintf("instructions exceed %d bytes or are invalid UTF-8", MaxInstructionsBytes)}
	}
	if def.Database != nil && (!utf8.ValidString(*def.Database) || strings.TrimSpace(*def.Database) == "" || len(*def.Database) > MaxPalaceDatabaseBytes) {
		return &ValidationError{Reason: "personal Palace database must be nonempty valid UTF-8 and at most 256 bytes"}
	}
	if err := validateInstructionRef(def.Persona); err != nil {
		return &ValidationError{Reason: "persona reference: " + err.Error()}
	}
	if err := validateInstructionRef(def.Role); err != nil {
		return &ValidationError{Reason: "role reference: " + err.Error()}
	}
	if bindings != nil && def.DefaultModelBindingID != "" {
		if _, ok := bindings[def.DefaultModelBindingID]; !ok {
			return &ValidationError{Reason: "default model binding is absent from the candidate configuration"}
		}
	}
	if def.Digest != "" && def.Digest != DefinitionDigest(def) {
		return &ValidationError{Reason: "definition digest does not match its typed content"}
	}
	return nil
}

func PrepareEdit(edit seam.StandingAgentEdit, refs map[string]uint64, bindings map[seam.OpaqueID]struct{}) (seam.StandingAgentDefinition, error) {
	return PrepareEditWithPrevious(edit, refs, nil, bindings)
}

func PrepareEditWithPrevious(edit seam.StandingAgentEdit, refs map[string]uint64, previous *seam.StandingAgentDefinition, bindings map[seam.OpaqueID]struct{}) (seam.StandingAgentDefinition, error) {
	if err := ValidateReferences(refs); err != nil {
		return seam.StandingAgentDefinition{}, err
	}
	current := refs[string(edit.StandingAgentID)]
	if edit.ExpectedDefinitionRevision != current {
		return seam.StandingAgentDefinition{}, &ValidationError{Reason: "definition revision is stale"}
	}
	if current == ^uint64(0) {
		return seam.StandingAgentDefinition{}, &ValidationError{Reason: "definition revision cannot advance"}
	}
	if current == 0 && len(refs) >= MaxDefinitions {
		return seam.StandingAgentDefinition{}, &ValidationError{Reason: "at most 128 definitions may be configured"}
	}
	definition := seam.StandingAgentDefinition{StandingAgentID: edit.StandingAgentID, Revision: current + 1, DisplayName: edit.DisplayName, Enabled: edit.Enabled, Instructions: edit.Instructions, DefaultModelBindingID: edit.DefaultModelBindingID}
	if edit.PalaceSources == nil {
		if previous != nil {
			definition.Persona = seam.ClonePalaceInstructionRef(previous.Persona)
			definition.Role = seam.ClonePalaceInstructionRef(previous.Role)
		}
	} else {
		definition.Persona = seam.ClonePalaceInstructionRef(edit.PalaceSources.Persona)
		definition.Role = seam.ClonePalaceInstructionRef(edit.PalaceSources.Role)
	}
	if err := ValidateDefinition(definition, bindings); err != nil {
		return seam.StandingAgentDefinition{}, err
	}
	definition.Digest = DefinitionDigest(definition)
	return definition, nil
}

func DefinitionDigest(def seam.StandingAgentDefinition) string {
	input := struct {
		StandingAgentID       seam.OpaqueID              `json:"standing_agent_id"`
		Revision              uint64                     `json:"revision"`
		DisplayName           string                     `json:"display_name"`
		Enabled               bool                       `json:"enabled"`
		Instructions          string                     `json:"instructions"`
		DefaultModelBindingID seam.OpaqueID              `json:"default_model_binding_id"`
		Persona               *seam.PalaceInstructionRef `json:"persona,omitempty"`
		Role                  *seam.PalaceInstructionRef `json:"role,omitempty"`
	}{def.StandingAgentID, def.Revision, def.DisplayName, def.Enabled, def.Instructions, def.DefaultModelBindingID, def.Persona, def.Role}
	raw, _ := json.Marshal(input)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validateInstructionRef(ref *seam.PalaceInstructionRef) error {
	if ref == nil {
		return nil
	}
	if !utf8.ValidString(ref.Database) || strings.TrimSpace(ref.Database) == "" || len(ref.Database) > MaxPalaceDatabaseBytes {
		return fmt.Errorf("database must be nonempty valid UTF-8 and at most %d bytes", MaxPalaceDatabaseBytes)
	}
	if ref.MemoryID <= 0 {
		return errors.New("memory ID must be positive")
	}
	if len(ref.Digest) != sha256.Size*2 || strings.ToLower(ref.Digest) != ref.Digest {
		return errors.New("digest must be lowercase SHA-256")
	}
	if _, err := hex.DecodeString(ref.Digest); err != nil {
		return errors.New("digest must be lowercase SHA-256")
	}
	return nil
}

func validateID(id seam.OpaqueID) error {
	if !utf8.ValidString(string(id)) || len(id) == 0 || len(id) > MaxIDBytes ||
		strings.IndexFunc(string(id), unicode.IsSpace) >= 0 {
		return &ValidationError{Reason: fmt.Sprintf("standing agent ID must be 1..%d valid UTF-8 bytes with no whitespace", MaxIDBytes)}
	}
	return nil
}

// ValidateID applies the one standing-agent identity rule to Palace Subjects
// before a definition is considered for election or boot.
func ValidateID(id seam.OpaqueID) error { return validateID(id) }
