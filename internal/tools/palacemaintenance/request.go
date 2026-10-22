package palacemaintenance

// request.go — strict decoding, the per-action field partition and the explicit
// gate arguments. Same header as family.go; a named split at a function boundary
// for CLAUDE.md's 300-line bound.
//
// W-native; no quarry provenance.
//
// ★ THE FOUR GATES ARE FOUR SEPARATE EXPLICIT ARGUMENTS, AND TWO OF THEM ARE
// REQUIRED.
//
// The contract: "A write happens only when dry_run is explicitly false, confirm
// explicitly true, preview_digest matches a preview this Store computed, and
// backup_receipt_id names a backup receipt this Store holds whose verify outcome
// is ok and whose set covers this database at or after the preview's Generation.
// Four gates that must agree are deliberate: a caller flipping one by habit,
// truncation or a hallucinated partial call lands on another preview instead of
// on the bytes." Its consumer paragraph asks the operator surface for "the three
// gates as separate explicit controls".
//
// `dry_run` and `confirm` are therefore decoded as POINTERS and an absent one is
// refused. This is the one place this leaf does refuse on its own account, and it
// refuses because neither available default is honest:
//
//   - defaulting dry_run to false, or confirm to true, would let a truncated or
//     partially hallucinated call write bytes on an argument the caller never
//     sent. That is the exact failure the four-gate design exists to stop.
//   - defaulting dry_run to true, or confirm to false — the quarry's choice at
//     quarry internal/agent/tools/palace/palace_maintenance.go:50-52 — silently
//     converts a caller's confirm into a preview. That is safe for the bytes and
//     dishonest about the request: the caller reads a preview receipt and cannot
//     tell that its own gate argument went missing. "Show state, never assert an
//     unobserved state" cuts both ways here.
//
// So a repair with either boolean absent is ERR-PROTOCOL-UNQUALIFIED naming which
// gate was not sent, before the service is called at all. The other two gates are
// NOT required here: an absent preview_digest or backup_receipt_id is a legitimate
// request (it is how a caller asks for a plan), and which gate held is the
// service's answer to give, in the receipt's own `Gate` field.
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

// repairRequest is action `repair`: the gated write. It does NOT embed
// seam.PalaceMaintenanceRepairRequest, because two of its fields must be
// pointers here (see "THE FOUR GATES" above) and one is renamed on the wire; the
// mapping to the seam struct is `request()` below, field for field, with no value
// altered.
type repairRequest struct {
	Action          string  `json:"action"`
	Database        string  `json:"database"`
	CommandID       string  `json:"command_id"`
	RepairAction    string  `json:"repair_action"`
	DryRun          *bool   `json:"dry_run"`
	Confirm         *bool   `json:"confirm"`
	IDs             []int64 `json:"ids"`
	BackupReceiptID string  `json:"backup_receipt_id"`
	PreviewDigest   string  `json:"preview_digest"`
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
		"repair takes action, database, command_id, repair_action, dry_run, confirm and the optional ids, backup_receipt_id and preview_digest only"); err != nil {
		return repairRequest{}, err
	}
	if p.Action != actionRepair {
		return repairRequest{}, invalid("action must be repair")
	}
	// The only refusals this leaf makes on its own account. Both name the gate
	// that was not sent, so a caller whose call was truncated can see which
	// argument went missing rather than reading a preview it did not ask for.
	if p.DryRun == nil {
		return repairRequest{}, invalid("repair requires the dry_run gate explicitly: send dry_run true for a plan or dry_run false to write, never omit it")
	}
	if p.Confirm == nil {
		return repairRequest{}, invalid("repair requires the confirm gate explicitly: send confirm false for a plan or confirm true to write, never omit it")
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

// request maps the wire shape onto the seam command, field for field. The two
// gate booleans are dereferenced only after decodeRepair has established that
// both were sent, so no default is ever applied. The id list is copied so the
// service never holds the decoder's slice, and an absent list stays nil: the
// contract's "optional explicit ids list" means absence selects the whole
// finding set, which is the service's decision and not a value this leaf fills
// in.
func (p repairRequest) request() seam.PalaceMaintenanceRepairRequest {
	out := seam.PalaceMaintenanceRepairRequest{
		CommandID:       p.CommandID,
		Database:        p.Database,
		Action:          p.RepairAction,
		DryRun:          *p.DryRun,
		Confirm:         *p.Confirm,
		BackupReceiptID: p.BackupReceiptID,
		PreviewDigest:   p.PreviewDigest,
	}
	if p.IDs != nil {
		out.IDs = append([]int64(nil), p.IDs...)
	}
	return out
}
