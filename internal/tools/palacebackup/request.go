package palacebackup

// request.go — strict decoding and the per-action field partition for
// palace_backup's five actions. Same header as family.go; a named split at a
// function boundary for CLAUDE.md's 300-line bound.
//
// W-native; no quarry provenance.
//
// ★ THE PARTITION IS THE WHOLE POINT, AND IT IS THE DECODER'S.
// palace-backup.v1.md: "Strict action-specific JSON decoding; unknown or trailing
// fields and fields belonging to ANOTHER ACTION are rejected, not ignored", and
// internal/seam/palace_backup.go states the partition field by field:
//
//	backup:   command_id, databases, optional expected_generation.
//	          set_id and target_dir are REFUSED.
//	restore:  command_id, set_id, target_dir.
//	          databases and expected_generation are REFUSED — the restored
//	          databases are exactly the named set's own.
//	rehearse: command_id, databases, target_dir.
//	          set_id and expected_generation are REFUSED.
//	list:     optional database.
//	verify:   set_id.
//
// So each action decodes into its OWN struct with DisallowUnknownFields, and the
// refusal falls out of the shape rather than out of a hand-written exclusion list
// that could drift from the seam. A caller who sent `databases` to a restore is
// told, rather than having it silently ignored while the set's own database list
// decided what was written — an accepted field that does nothing is an unobserved
// state, and here it would be an unobserved state about which bytes moved.
//
// ★ command_id IS REQUIRED ON THE THREE COMMANDS, AND THIS LEAF REFUSES ITS
// ABSENCE. It is the replay key: "the same database set plus command ID plus exact
// normalized request digest replays the original receipt before any generation
// check, including after reopen, and takes no second copy". A command sent without
// one cannot be retried safely after an ambiguous cancellation, which is the exact
// situation the key exists for, so an absent command_id is refused here by name
// rather than reaching a copier that would take bytes no caller can address. The
// backup leaf validates its content (nonblank UTF-8, at most 128 bytes); this
// leaf only refuses its ABSENCE, and says which action needed it.
//
// Nothing else is refused here. Whether a target directory is absolute, outside
// the store root and empty, whether a database is catalogued, and whether a set id
// exists are the backup leaf's own refusals with the backup leaf's own causes.

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	actionBackup   = "backup"
	actionRestore  = "restore"
	actionRehearse = "rehearse"
	actionList     = "list"
	actionVerify   = "verify"
)

// backupRequest is action `backup`: the databases to copy, and optionally the
// Generation each is expected to be at.
type backupRequest struct {
	Action             string            `json:"action"`
	CommandID          string            `json:"command_id"`
	Databases          []string          `json:"databases"`
	ExpectedGeneration map[string]string `json:"expected_generation"`
}

// restoreRequest is action `restore`: one recorded set reconstructed into one
// empty target directory. It has no `databases` field on purpose — the set names
// its own.
type restoreRequest struct {
	Action    string `json:"action"`
	CommandID string `json:"command_id"`
	SetID     string `json:"set_id"`
	TargetDir string `json:"target_dir"`
}

// rehearseRequest is action `rehearse`: back the CURRENT databases up and
// reconstruct that set twice under target_dir.
type rehearseRequest struct {
	Action    string   `json:"action"`
	CommandID string   `json:"command_id"`
	Databases []string `json:"databases"`
	TargetDir string   `json:"target_dir"`
}

// listRequest is action `list`: every recorded set, or only those naming one
// database. It embeds the seam query, whose one field is optional.
type listRequest struct {
	Action string `json:"action"`
	seam.PalaceBackupListQuery
}

// verifyRequest is action `verify`: one recorded set re-decoded and re-compared.
type verifyRequest struct {
	Action string `json:"action"`
	seam.PalaceBackupVerifyQuery
}

// actionProbe reads ONLY the action, so the handler can route to the right strict
// decode without the probe rejecting a field that belongs to the shape it has not
// chosen yet.
type actionProbe struct {
	Action string `json:"action"`
}

// decodeAction applies the request bound and reads the action, so an oversized
// payload is refused once before any shape is attempted.
func decodeAction(raw []byte) (string, error) {
	if len(raw) > maxArguments {
		return "", invalid("Palace backup arguments exceed the request bound")
	}
	var probe actionProbe
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "", invalid("Palace backup arguments are invalid JSON")
	}
	switch probe.Action {
	case actionBackup, actionRestore, actionRehearse, actionList, actionVerify:
		return probe.Action, nil
	default:
		return "", invalid("action must be backup, restore, rehearse, list or verify")
	}
}

// mutationRequest is the one command envelope the three write actions share, built
// from whichever action-specific struct decoded. The three structs exist so the
// DECODER enforces the partition; this is what the service is handed afterwards.
type mutationRequest struct {
	mutation seam.PalaceBackupMutation
}

func (p mutationRequest) request() seam.PalaceBackupMutation { return p.mutation }

// decodeMutation applies the action's own strict shape and maps it onto the seam
// envelope. Slices and maps are copied so the service never holds the decoder's
// backing store, and an absent one stays nil so the backup leaf's own "1 to 64,
// each catalogued" refusal sees absence as absence.
func decodeMutation(raw []byte, action string) (mutationRequest, error) {
	switch action {
	case actionBackup:
		var p backupRequest
		if err := strictDecode(raw, &p, actionBackup,
			"backup takes action, command_id, databases and the optional expected_generation only; set_id and target_dir belong to restore"); err != nil {
			return mutationRequest{}, err
		}
		if err := requireCommandID(p.CommandID, actionBackup); err != nil {
			return mutationRequest{}, err
		}
		return mutationRequest{mutation: seam.PalaceBackupMutation{CommandID: p.CommandID, Action: actionBackup,
			Databases: copyNames(p.Databases), ExpectedGeneration: copyGenerations(p.ExpectedGeneration)}}, nil
	case actionRestore:
		var p restoreRequest
		if err := strictDecode(raw, &p, actionRestore,
			"restore takes action, command_id, set_id and target_dir only; the restored databases are the set's own, so databases and expected_generation are refused"); err != nil {
			return mutationRequest{}, err
		}
		if err := requireCommandID(p.CommandID, actionRestore); err != nil {
			return mutationRequest{}, err
		}
		return mutationRequest{mutation: seam.PalaceBackupMutation{CommandID: p.CommandID, Action: actionRestore,
			SetID: p.SetID, TargetDir: p.TargetDir}}, nil
	default:
		var p rehearseRequest
		if err := strictDecode(raw, &p, actionRehearse,
			"rehearse takes action, command_id, databases and target_dir only; it makes its own set, so set_id and expected_generation are refused"); err != nil {
			return mutationRequest{}, err
		}
		if err := requireCommandID(p.CommandID, actionRehearse); err != nil {
			return mutationRequest{}, err
		}
		return mutationRequest{mutation: seam.PalaceBackupMutation{CommandID: p.CommandID, Action: actionRehearse,
			Databases: copyNames(p.Databases), TargetDir: p.TargetDir}}, nil
	}
}

func decodeList(raw []byte) (listRequest, error) {
	var p listRequest
	if err := strictDecode(raw, &p, actionList, "list takes action and the optional database only"); err != nil {
		return listRequest{}, err
	}
	if p.Action != actionList {
		return listRequest{}, invalid("action must be list")
	}
	return p, nil
}

func decodeVerify(raw []byte) (verifyRequest, error) {
	var p verifyRequest
	if err := strictDecode(raw, &p, actionVerify, "verify takes action and set_id only"); err != nil {
		return verifyRequest{}, err
	}
	if p.Action != actionVerify {
		return verifyRequest{}, invalid("action must be verify")
	}
	return p, nil
}

func (p listRequest) query() seam.PalaceBackupListQuery     { return p.PalaceBackupListQuery }
func (p verifyRequest) query() seam.PalaceBackupVerifyQuery { return p.PalaceBackupVerifyQuery }

// requireCommandID is the one refusal this leaf makes on its own account, for the
// reason stated in the file header: the replay key must be present before any
// bytes are copied or installed.
func requireCommandID(commandID, action string) error {
	if commandID == "" {
		return invalid("Palace backup " + action + " requires command_id: it is the replay key that lets an uncertain command be retried without a second copy")
	}
	return nil
}

func copyNames(names []string) []string {
	if names == nil {
		return nil
	}
	return append([]string(nil), names...)
}

func copyGenerations(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for database, generation := range in {
		out[database] = generation
	}
	return out
}

// strictDecode is the one decode every action shares: unknown-field and
// trailing-JSON refusal. action names the caller in the refusal and shape says
// what that shape accepts, including which OTHER action a rejected field belongs
// to, so a caller who reached for the wrong shape is told where it lives.
func strictDecode(raw []byte, target any, action, shape string) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalid("Palace backup " + action + " arguments are invalid; " + shape)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("trailing Palace backup " + action + " arguments")
	}
	return nil
}
