package seam

// Wire types for gormlin.native.file-pick.v1, the operator override that opens
// the OS file chooser. The page names a purpose and an identity, never a path.

const SchemaNativeFilePick = "gormlin.native.file-pick.v1"

// FilePickPurpose is the closed, host-owned purpose vocabulary. A purpose
// decides the dialog's own title and file-type filter; the page supplies neither.
type FilePickPurpose string

const FilePickPurposeCodexExecutable FilePickPurpose = "codex-executable"

// FilePickStatus is what the operator did: chose a file, dismissed the dialog,
// or the picker could not complete.
type FilePickStatus string

const (
	FilePickSelected  FilePickStatus = "selected"
	FilePickCancelled FilePickStatus = "cancelled"
	FilePickFailed    FilePickStatus = "failed"
)

// NativeFilePickCommand is the whole page-supplied body: an identity for this
// opening and one purpose.
type NativeFilePickCommand struct {
	CommandID string          `json:"command_id"`
	Purpose   FilePickPurpose `json:"purpose"`
}

// NativeFilePickReply is one outcome. Status is one word a surface renders as
// glyph+word: selected, cancelled or failed. Path and Provenance are present only
// on selected; CauseType only on failed.
type NativeFilePickReply struct {
	SchemaVersion    string                     `json:"schema_version"`
	CommandID        string                     `json:"command_id"`
	Purpose          FilePickPurpose            `json:"purpose"`
	Status           FilePickStatus             `json:"status"`
	Path             string                     `json:"path,omitempty"`
	InstallationPath string                     `json:"installation_path,omitempty"`
	Provenance       CredentialSourceProvenance `json:"provenance,omitempty"`
	CauseType        RefusalCause               `json:"cause_type,omitempty"`
	ObservedAt       string                     `json:"observed_at"`
}
