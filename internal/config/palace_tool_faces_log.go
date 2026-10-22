package config

// palace_tool_faces_log.go — the log line for a face-list edit at its decision
// point: one line when an edit is refused, one when a change is applied. Each
// carries the configuration revision, the face IDs involved and the exact cause.
// Nothing is swallowed (CLAUDE.md, "Nothing is dropped on the floor").

import "github.com/jeffpierce/gormlin/internal/seam"

// faceIDs lists the IDs of faces in order, for a log field.
func faceIDs(faces []seam.FaceConfig) []string {
	ids := make([]string, 0, len(faces))
	for _, face := range faces {
		ids = append(ids, face.ID)
	}
	return ids
}

// logPalaceToolFaceRefusal records a refused face edit: the command, the revision
// it was observed at, the face IDs the request named and the cause. The legacy
// single-face patch names its face by the same ID rule the migration uses.
func (a *Authority) logPalaceToolFaceRefusal(cmd seam.ConfigApplyCommand, observed uint64, cause error) {
	requested := []string{}
	if cmd.Patch.PalaceToolFaces != nil {
		requested = append(requested, faceIDs(*cmd.Patch.PalaceToolFaces)...)
	}
	if cmd.Patch.PalaceToolFace != nil {
		requested = append(requested, migrateLegacyPalaceToolFace(*cmd.Patch.PalaceToolFace).ID)
	}
	a.log.Warn("palace tool faces edit refused", "module", "config", "receipt", true,
		"command_id", cmd.CommandID, "observed_revision", observed,
		"face_ids", requested, "cause", cause.Error())
}

// logPalaceToolFacesApplied records an applied change to the list. It logs only
// when the list actually changed, so an edit to another setting does not add a
// face line.
func (a *Authority) logPalaceToolFacesApplied(receipt seam.ConfigApplyReceipt, before, after []seam.FaceConfig) {
	if receipt.Outcome != "applied" || !PalaceToolFacesChanged(before, after) {
		return
	}
	var resulting any
	if receipt.ResultingRevision != nil {
		resulting = *receipt.ResultingRevision
	}
	a.log.Info("palace tool faces applied", "module", "config", "receipt", true,
		"command_id", receipt.CommandID, "receipt_id", receipt.ReceiptID,
		"resulting_revision", resulting, "face_ids_before", faceIDs(before),
		"face_ids_after", faceIDs(after))
}
