package standingagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (d *definitionInput) electionEdit() (seam.StandingAgentEdit, error) {
	if d.StandingAgentID == nil {
		return seam.StandingAgentEdit{}, errors.New("election save requires definition.standing_agent_id; do not put it at the top level")
	}
	if d.ExpectedDefinitionRevision == nil {
		return seam.StandingAgentEdit{}, errors.New("election save requires definition.expected_definition_revision (0 for a new identity)")
	}
	for _, field := range []string{"display_name", "enabled", "instructions", "default_model_binding_id", "palace_sources"} {
		if _, present := d.fields[field]; present {
			return seam.StandingAgentEdit{}, errors.New("election save accepts only definition.election source coordinates; remove inline definition fields")
		}
	}
	var election seam.StandingAgentElection
	dec := json.NewDecoder(bytes.NewReader(d.Election))
	dec.DisallowUnknownFields()
	if dec.Decode(&election) != nil || dec.Decode(&struct{}{}) != io.EOF || election.Database == "" || election.MemoryID <= 0 || election.ExpectedUpdatedAt == "" {
		return seam.StandingAgentEdit{}, errors.New("election requires database, positive memory_id, and exact expected_updated_at provenance")
	}
	return seam.StandingAgentEdit{StandingAgentID: seam.OpaqueID(*d.StandingAgentID), ExpectedDefinitionRevision: *d.ExpectedDefinitionRevision, Election: &election}, nil
}
