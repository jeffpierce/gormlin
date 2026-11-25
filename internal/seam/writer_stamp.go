// Gormlin-native; nothing ported.
//
// writer_stamp.go is the one definition of who wrote a Palace record. The host builds the stamp
// at dispatch and carries it on the context. The Store reads it from there and
// nowhere else. Nothing a caller sends can supply or override a stamp, so
// stamped output types and request input types stay separate structs.
package seam

import "context"

// Writer kinds. A route with no tool context uses its own route name instead
// (for example WriterKindMemoryBankGUI). The kind is never left to default to
// the prime.
const (
	WriterKindLocalGUI          = "local-gui"
	WriterKindWork              = "work"
	WriterKindToolFace          = FaceOriginKind
	WriterKindMemoryBankGUI     = "memory-bank-gui"
	WriterKindBrowserImport     = "browser-import"
	WriterKindMaintenanceRepair = "maintenance-repair"
	WriterKindHostAPI           = "host-api"
)

// WriterNotRecordedLabel is what a reader shows for a record written before
// stamps existed. Such a record is never backfilled by guessing.
const WriterNotRecordedLabel = "writer not recorded"

// WriterStamp records who wrote one Palace record or edge. An empty field
// means "not known". It never means a default.
//
//   - Kind: local-gui, work, tool-face, or the route name of a context-free path.
//   - Principal: the standing agent id for in-app turns, "face:<face id>" for a
//     face, empty for a context-free path. Never Origin.ID.
//   - FaceRole: for a face only, the standing agent whose tools the face serves
//     (the face's configured role). The Palace role guard reads it to tell a face
//     serving Prime from any other face. Empty for every non-face writer.
//   - Provenance, Refusal: the host's verdict on whether this in-app writer is Prime's own
//     conversation or delegated work (tools.PrimeMutationAuthority), stamped by the Palace
//     memory tool on a save. Refusal is empty when allowed. The role guard reads them so a
//     DAG task or spawned agent running as Prime cannot write roles. Empty for every other writer.
//   - OperationID: the host operation, or for a face a process-independent id.
//   - UsageAttemptID, Model, Route: the exact admitted provider attempt. A face
//     leaves these empty because it can't know the caller's model.
type WriterStamp struct {
	Kind           string `json:"kind"`
	Principal      string `json:"principal,omitempty"`
	FaceRole       string `json:"face_role,omitempty"`
	Provenance     string `json:"provenance,omitempty"`
	Refusal        string `json:"refusal,omitempty"`
	OperationID    string `json:"operation_id,omitempty"`
	UsageAttemptID string `json:"usage_attempt_id,omitempty"`
	Model          string `json:"model,omitempty"`
	Route          string `json:"route,omitempty"`
}

// FacePrincipal is the principal spelling for a tool face.
func FacePrincipal(faceID string) string { return "face:" + faceID }

// WrittenBy is the wire rendering of a stamp on every memory output shape
// (get, query rows, recall rows, bootstrap stubs and handoff). Label is the
// short human string. The rest is the stamp, for details and logs.
type WrittenBy struct {
	Label string `json:"label"`
	WriterStamp
}

// NewWrittenBy renders a stored stamp. A nil stamp is a legacy record. The
// label for a known stamp is supplied by the caller that can resolve a
// principal to a display name, so this package holds no agent directory.
func NewWrittenBy(stamp *WriterStamp, label string) WrittenBy {
	if stamp == nil {
		return WrittenBy{Label: WriterNotRecordedLabel}
	}
	return WrittenBy{Label: label, WriterStamp: *stamp}
}

type writerStampKey struct{}

// WithWriter puts the host-built stamp on ctx. Only host dispatch code calls
// this: the in-app tool dispatch, the face transport, and context-free routes
// naming themselves.
func WithWriter(ctx context.Context, stamp WriterStamp) context.Context {
	return context.WithValue(ctx, writerStampKey{}, stamp)
}

// WriterFrom returns the stamp on ctx. ok is false when no host code stamped
// this context. A Store write path that gets ok=false records
// WriterStamp{Kind: WriterKindHostAPI} and logs it, rather than guessing.
func WriterFrom(ctx context.Context) (WriterStamp, bool) {
	stamp, ok := ctx.Value(writerStampKey{}).(WriterStamp)
	return stamp, ok
}
