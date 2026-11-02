package palacemaintenance

// request.go — strict decoding and the per-action field partition. Same header as family.go; a named split at a function boundary
// for CLAUDE.md's 300-line bound.
//
// W-native; no quarry provenance.
//
// ★ THE REPAIR'S OWN ACTION IS SPELLED `repair_action` ON THE WIRE.
// The contract's repair request field is named `action`
// (seam.PalaceMaintenanceRepairRequest.Action, json `action`), but this family's
// own action selector already owns that key: "Tool palace_maintenance has actions
// audit and repair". One key cannot carry both without the caller guessing which
// one a value belongs to. `repair_action` is the second key, mapped onto
// PalaceMaintenanceRepairRequest.Action unchanged, and the vocabulary
// (repair_subjects, prune_edges) is the contract's. Nothing else is renamed.
//
// ★ THE PARTITION IS THE DECODER'S. Each action decodes into its own struct with
// DisallowUnknownFields, so every repair field is an unknown field on an `audit`
// call and every page field is an unknown field on a `repair` call. An accepted
// field that does nothing is an unobserved state.

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	actionAudit  = "audit"
	actionRepair = "repair"
)

// auditRequest is action `audit`: the read. Every field beyond action is the
// seam audit query's own, and nothing here defaults one — an absent freshness or
// limit travels as the zero value so the projection applies its documented
// default and this leaf cannot drift from it.
type auditRequest struct {
	Action string `json:"action"`
	seam.PalaceMaintenanceAuditQuery
}

// repairRequest is action `repair`. It does not embed
// seam.PalaceMaintenanceRepairRequest because its action is renamed on the wire;
// request() below maps it field for field.
type repairRequest struct {
	Action       string  `json:"action"`
	Database     string  `json:"database"`
	RepairAction string  `json:"repair_action"`
	IDs          []int64 `json:"ids"`
}

// actionProbe reads ONLY the action, so the handler can route to the right
// strict decode without the probe rejecting a field that belongs to the shape it
// has not chosen yet.
type actionProbe struct {
	Action string `json:"action"`
}

// decodeAction applies the request bound and reads the action, so an oversized
// payload is refused once before either shape is attempted.
func decodeAction(raw []byte) (string, error) {
	if len(raw) > maxArguments {
		return "", invalid("Palace maintenance arguments exceed the request bound")
	}
	var probe actionProbe
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "", invalid("Palace maintenance arguments are invalid JSON")
	}
	if probe.Action != actionAudit && probe.Action != actionRepair {
		return "", invalid("action must be audit or repair")
	}
	return probe.Action, nil
}

func decodeAudit(raw []byte) (auditRequest, error) {
	var p auditRequest
	if err := strictDecode(raw, &p, actionAudit,
		"audit takes action, database and the page options offset, limit, freshness and include_rows only"); err != nil {
		return auditRequest{}, err
	}
	if p.Action != actionAudit {
		return auditRequest{}, invalid("action must be audit")
	}
	return p, nil
}

func decodeRepair(raw []byte) (repairRequest, error) {
	var p repairRequest
	if err := strictDecode(raw, &p, actionRepair,
		"repair takes action, database, repair_action and the optional ids only"); err != nil {
		return repairRequest{}, err
	}
	if p.Action != actionRepair {
		return repairRequest{}, invalid("action must be repair")
	}
	return p, nil
}

// strictDecode is the one decode both actions share: unknown-field and
// trailing-JSON refusal. action names the caller in the refusal and shape says
// what that shape accepts.
func strictDecode(raw []byte, target any, action, shape string) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalid("Palace maintenance " + action + " arguments are invalid; " + shape)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("trailing Palace maintenance " + action + " arguments")
	}
	return nil
}

// query hands the seam query to the service unchanged: the promoted fields ARE
// the seam query, so there is no conversion step in which a value could be
// altered.
func (p auditRequest) query() seam.PalaceMaintenanceAuditQuery {
	return p.PalaceMaintenanceAuditQuery
}

// request maps the wire shape onto the seam command, field for field. The id
// list is copied so the service never holds the decoder's slice; an absent list
// stays nil, which the service reads as "every empty subject".
func (p repairRequest) request() seam.PalaceMaintenanceRepairRequest {
	out := seam.PalaceMaintenanceRepairRequest{Database: p.Database, Action: p.RepairAction}
	if p.IDs != nil {
		out.IDs = append([]int64(nil), p.IDs...)
	}
	return out
}
