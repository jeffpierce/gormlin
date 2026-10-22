package palacebackup

// request_test.go — W-native; no quarry provenance. A NAMED SPLIT of family_test.go at
// the refusal boundary, for CLAUDE.md's 300-line bound, matching the production split
// (request.go). Same header as family_test.go; the recording service, the call helper
// and the refusal helper are shared from it.
//
// It carries the refusal half: the per-action field partition (the assertion that fails
// if the three command structs are ever collapsed into one), the required command_id,
// the backup leaf's own typed codes surviving, the nil-service unavailable refusal, and
// the advertised definition a face lists.

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// THE PARTITION. Each action refuses the fields that belong to another, and command_id
// is refused by name when absent from a command.
func TestActionsRefuseEachOthersFields(t *testing.T) {
	service := &recordingBackup{}
	for name, arguments := range map[string]string{
		"set_id on backup":     `{"action":"backup","command_id":"c","databases":["p"],"set_id":"set-a"}`,
		"target_dir on backup": `{"action":"backup","command_id":"c","databases":["p"],"target_dir":"C:/x"}`,
		"databases on restore": `{"action":"restore","command_id":"c","set_id":"s","target_dir":"C:/x","databases":["p"]}`,
		"expected_generation on restore": `{"action":"restore","command_id":"c","set_id":"s","target_dir":"C:/x",` +
			`"expected_generation":{"p":"d"}}`,
		"set_id on rehearse":              `{"action":"rehearse","command_id":"c","databases":["p"],"set_id":"s"}`,
		"expected_generation on rehearse": `{"action":"rehearse","command_id":"c","databases":["p"],"expected_generation":{"p":"d"}}`,
		"set_id on list":                  `{"action":"list","set_id":"s"}`,
		"database on verify":              `{"action":"verify","set_id":"s","database":"p"}`,
		"command_id on verify":            `{"action":"verify","set_id":"s","command_id":"c"}`,
		"unknown field":                   `{"action":"list","nope":1}`,
		"trailing JSON":                   `{"action":"list"} {}`,
		"unknown action":                  `{"action":"prune","command_id":"c"}`,
		"absent action":                   `{"command_id":"c","databases":["p"]}`,
	} {
		_, err := callBackup(t, service, arguments)
		typed := refusal(t, err)
		if typed.Code != seam.CodeProtocolUnqualified {
			t.Errorf("%s: code = %s, want %s", name, typed.Code, seam.CodeProtocolUnqualified)
		}
	}
	if len(service.mutations) != 0 || len(service.lists) != 0 || len(service.verifies) != 0 {
		t.Fatalf("a refused request still reached the service: mutations=%d lists=%d verifies=%d",
			len(service.mutations), len(service.lists), len(service.verifies))
	}
}

// command_id is the replay key, so its absence is refused BEFORE any bytes could be
// copied or installed, and the refusal names the action that needed it.
func TestCommandsRequireCommandID(t *testing.T) {
	service := &recordingBackup{}
	for action, arguments := range map[string]string{
		"backup":   `{"action":"backup","databases":["prime"]}`,
		"restore":  `{"action":"restore","set_id":"set-a","target_dir":"C:/x"}`,
		"rehearse": `{"action":"rehearse","databases":["prime"],"target_dir":"C:/x"}`,
	} {
		_, err := callBackup(t, service, arguments)
		typed := refusal(t, err)
		if typed.Code != seam.CodeProtocolUnqualified {
			t.Errorf("%s: code = %s, want %s", action, typed.Code, seam.CodeProtocolUnqualified)
		}
		if !contains(typed.Message, action) || !contains(typed.Message, "command_id") {
			t.Errorf("%s: refusal %q names neither the action nor command_id", action, typed.Message)
		}
	}
	if len(service.mutations) != 0 {
		t.Fatalf("a command with no command_id reached the service %d time(s)", len(service.mutations))
	}
	// The two READS do not require one: neither writes and neither replays.
	for _, arguments := range []string{`{"action":"list"}`, `{"action":"verify","set_id":"s"}`} {
		if _, err := callBackup(t, service, arguments); err != nil {
			t.Errorf("%s was refused for want of a command_id it does not need: %v", arguments, err)
		}
	}
}

func contains(haystack, needle string) bool {
	for index := 0; index+len(needle) <= len(haystack); index++ {
		if haystack[index:index+len(needle)] == needle {
			return true
		}
	}
	return false
}

// A service refusal keeps its own code. The four checked are the four the contract
// names, and a caller must be able to tell them apart without parsing a message.
func TestServiceRefusalKeepsItsOwnTypedCode(t *testing.T) {
	for name, want := range map[string]seam.Code{
		"backup_artifact_undecodable": seam.CodeRouteUnavailable,
		"backup_generation_moved":     seam.CodeGenerationStale,
		"conflicting command key":     seam.CodeCommitConflict,
		"invalid request":             seam.CodeProtocolUnqualified,
	} {
		service := &recordingBackup{failWith: seam.TypedError{Code: want, Message: name,
			UnderlyingCause: seam.UnderlyingCause{Source: "palace.backup", Type: name}}}
		_, err := callBackup(t, service, `{"action":"backup","command_id":"bk-1","databases":["prime"]}`)
		typed := refusal(t, err)
		if typed.Code != want {
			t.Errorf("%s: code = %s, want %s (the backup leaf's own)", name, typed.Code, want)
		}
		if typed.Message != name {
			t.Errorf("%s: message = %q, want the leaf's own", name, typed.Message)
		}
	}
}

// A nil service refuses every action with a typed unavailable code and no body: an
// empty `list` must never be how an operator learns this host cannot back up.
func TestNilServiceRefusesEveryAction(t *testing.T) {
	for _, arguments := range []string{
		`{"action":"backup","command_id":"c","databases":["p"]}`,
		`{"action":"restore","command_id":"c","set_id":"s","target_dir":"C:/x"}`,
		`{"action":"rehearse","command_id":"c","databases":["p"],"target_dir":"C:/x"}`,
		`{"action":"list"}`,
		`{"action":"verify","set_id":"s"}`,
	} {
		result, err := callBackup(t, nil, arguments)
		typed := refusal(t, err)
		if typed.Code != seam.CodeRouteUnavailable {
			t.Errorf("%s: code = %s, want %s", arguments, typed.Code, seam.CodeRouteUnavailable)
		}
		if result.Content != "" {
			t.Errorf("%s: an unavailable family returned a body: %q", arguments, result.Content)
		}
	}
}

// The advertised definition is what a face lists, so the family name and the five
// actions are part of the wire contract.
func TestDefinitionAdvertisesTheFiveActionsWithAParsableSchema(t *testing.T) {
	definition := Definition()
	if definition.Name != FamilyName {
		t.Fatalf("definition name = %q, want FamilyName %q", definition.Name, FamilyName)
	}
	if FamilyName != "palace_backup" {
		t.Fatalf("FamilyName = %q, want palace_backup", FamilyName)
	}
	var schema struct {
		AdditionalProperties bool `json:"additionalProperties"`
		Properties           struct {
			Action struct {
				Enum []string `json:"enum"`
			} `json:"action"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
		t.Fatalf("the advertised schema is not valid JSON: %v", err)
	}
	if schema.AdditionalProperties {
		t.Error("the advertised schema allows additional properties; the decoder refuses them")
	}
	want := map[string]bool{"backup": false, "restore": false, "rehearse": false, "list": false, "verify": false}
	for _, action := range schema.Properties.Action.Enum {
		if _, ok := want[action]; !ok {
			t.Errorf("the schema advertises an unknown action %q", action)
			continue
		}
		want[action] = true
	}
	for action, advertised := range want {
		if !advertised {
			t.Errorf("the schema does not advertise action %q", action)
		}
	}
}
