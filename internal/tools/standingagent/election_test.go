package standingagent

import (
	"encoding/json"
	"testing"
)

func TestDefinitionInputCarriesExactAdminElectionCoordinates(t *testing.T) {
	p, err := decode([]byte(`{"action":"save","expected_revision":8,"definition":{"standing_agent_id":"agent:writer","expected_definition_revision":3,"election":{"database":"agents","memory_id":42,"expected_updated_at":"2026-10-16T12:00:00Z"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	edit, err := p.Definition.edit()
	if err != nil {
		t.Fatal(err)
	}
	if edit.Election == nil || edit.Election.Database != "agents" || edit.Election.MemoryID != 42 || edit.Election.ExpectedUpdatedAt != "2026-10-16T12:00:00Z" || edit.DisplayName != "" || edit.Instructions != "" {
		t.Fatalf("election edit did not preserve exact source coordinates without copied body: %+v", edit)
	}
}

func TestDefinitionElectionRejectsInlineBodiesAndUnqualifiedSource(t *testing.T) {
	for _, input := range []string{
		`{"standing_agent_id":"agent:writer","expected_definition_revision":3,"display_name":"Writer","election":{"database":"agents","memory_id":42,"expected_updated_at":"now"}}`,
		`{"standing_agent_id":"agent:writer","expected_definition_revision":3,"election":{"database":"agents","memory_id":42}}`,
		`{"standing_agent_id":"agent:writer","expected_definition_revision":3,"election":{"database":"agents","memory_id":42,"expected_updated_at":"now","body":"must not be accepted"}}`,
	} {
		var definition definitionInput
		if err := json.Unmarshal([]byte(input), &definition); err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(input), &fields); err != nil {
			t.Fatal(err)
		}
		definition.fields = fields
		if _, err := definition.edit(); err == nil {
			t.Fatalf("accepted invalid election input: %s", input)
		}
	}
}
