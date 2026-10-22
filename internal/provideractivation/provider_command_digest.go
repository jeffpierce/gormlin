package provideractivation

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Old saved enrollment intents precede digest calculation. Recompute their
// original scalar encoding only when absent; an existing historical digest is
// preserved so replay cannot silently change the command's durable identity.
func providerCredentialPlanBytes(cmd ProviderCommand) ([]byte, error) {
	var raw []byte
	var err error
	if cmd.legacyGrantEncoding {
		scalar := make(map[string]int64, len(cmd.RouteGrantRevisions))
		for id, modes := range cmd.RouteGrantRevisions {
			if len(modes) != 1 {
				return nil, failure("legacy_route_grant_identity_invalid")
			}
			for _, revision := range modes {
				scalar[id] = revision
			}
		}
		raw, err = json.Marshal(struct {
			Plans          []credentialauthority.ActivationPlan
			Grants         map[string]int64
			RouteGrants    map[string]int64
			SubjectIntents []credentialauthority.SubjectPinIntent `json:",omitempty"`
		}{cmd.Credentials, cmd.GrantRevisions, scalar, cmd.SubjectIntents})
	} else {
		raw, err = json.Marshal(struct {
			Plans          []credentialauthority.ActivationPlan
			Grants         map[string]int64
			RouteGrants    map[string]map[seam.ExecutionMode]int64
			SubjectIntents []credentialauthority.SubjectPinIntent `json:",omitempty"`
		}{cmd.Credentials, cmd.GrantRevisions, cmd.RouteGrantRevisions, cmd.SubjectIntents})
	}
	if err != nil {
		return nil, failure("credential_plan_digest")
	}
	return raw, nil
}
