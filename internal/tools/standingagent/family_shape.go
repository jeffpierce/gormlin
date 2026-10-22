package standingagent

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateActionShape(p request) error {
	switch *p.Action {
	case "list":
		if p.has("standing_agent_id") || p.has("expected_revision") || p.has("definition") {
			return errors.New("list accepts only action")
		}
	case "get":
		if !p.has("standing_agent_id") || p.StandingAgentID == nil || *p.StandingAgentID == "" || p.has("expected_revision") || p.has("definition") {
			return errors.New("get requires only top-level standing_agent_id")
		}
	case "save":
		if p.has("standing_agent_id") {
			return errors.New("save identity belongs only in definition.standing_agent_id; remove the duplicate top-level standing_agent_id")
		}
		if !p.has("expected_revision") || p.ExpectedRevision == nil {
			return errors.New("save requires top-level expected_revision (the current global config revision)")
		}
		if !p.has("definition") || p.Definition == nil {
			return errors.New("save requires definition with standing_agent_id and expected_definition_revision")
		}
	default:
		return errors.New("action must be list, get, or save")
	}
	return nil
}

func (d *definitionInput) edit() (seam.StandingAgentEdit, error) {
	if len(d.Election) != 0 {
		return d.electionEdit()
	}
	if d.StandingAgentID == nil {
		return seam.StandingAgentEdit{}, errors.New("inline save requires definition.standing_agent_id")
	}
	if d.ExpectedDefinitionRevision == nil {
		return seam.StandingAgentEdit{}, errors.New("save requires definition.expected_definition_revision (0 for a new identity)")
	}
	for _, field := range []struct {
		name string
		set  bool
	}{{"display_name", d.DisplayName != nil}, {"enabled", d.Enabled != nil}, {"instructions", d.Instructions != nil}} {
		if !field.set {
			return seam.StandingAgentEdit{}, fmt.Errorf("inline save is missing definition.%s; for a Palace election use definition.election instead", field.name)
		}
	}
	defaultBinding := ""
	if d.DefaultModelBindingID != nil {
		defaultBinding = *d.DefaultModelBindingID
	}
	var sources *seam.PalaceInstructionSources
	if len(d.PalaceSources) != 0 {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(d.PalaceSources, &fields); err != nil || len(fields) != 2 || fields["persona"] == nil || fields["role"] == nil {
			return seam.StandingAgentEdit{}, errors.New("palace_sources must explicitly contain persona and role")
		}
		persona, err := decodeRef(fields["persona"])
		if err != nil {
			return seam.StandingAgentEdit{}, err
		}
		role, err := decodeRef(fields["role"])
		if err != nil {
			return seam.StandingAgentEdit{}, err
		}
		sources = &seam.PalaceInstructionSources{Persona: persona, Role: role}
	}
	return seam.StandingAgentEdit{StandingAgentID: seam.OpaqueID(*d.StandingAgentID), ExpectedDefinitionRevision: *d.ExpectedDefinitionRevision,
		DisplayName: *d.DisplayName, Enabled: *d.Enabled, Instructions: *d.Instructions,
		DefaultModelBindingID: seam.OpaqueID(defaultBinding), PalaceSources: sources}, nil
}
