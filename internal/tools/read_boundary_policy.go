package tools

import (
	"context"
	"io/fs"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

func (p TierPolicy) projectReadBoundary(ctx context.Context, origin Origin, family string) *ReadBoundary {
	if origin.PermissionTier.Tier != seam.PermissionTierProject {
		return nil
	}
	var added []toolperm.AddedFolder
	if p.SecurityRules != nil {
		includeAsk := family != "browser"
		added = toolperm.AddedFolders(p.SecurityRules(), toolperm.SubjectChain("fs", "read", "", ""),
			string(ExecutionContextFrom(ctx).StandingAgentID), includeAsk)
	}
	return NewReadBoundary(origin.WorkspaceRoots, added, p.sources())
}

func (p TierPolicy) sources() CredentialSources {
	return CredentialSources{DataRoot: p.DataRoot, CodexHome: p.CodexHome, ClaudeCredentialsPath: p.ClaudeCredentialsPath,
		EnrolledFiles: p.EnrolledCredentialFiles, ProgramDir: p.ProgramDir, HostPrograms: p.HostPrograms}
}

// projectReadOnly is why no Project-tier write in these workspace folders is
// allowed, by the same decision Project commands get; nil when they are.
func (p TierPolicy) projectReadOnly(roots []string) *seam.ProjectReadOnly {
	for _, root := range roots {
		if why := credentialpaths.ProjectReadOnly(root, p.sources()); why != nil {
			return why
		}
	}
	return nil
}

// ReadBoundaryPolicy is a Policy that also hands the admitted handler the
// boundary it decided with, so the handler checks what it really opens: every
// entry a list or search walks, the file a read or an artifact opens, and the
// page a browser reads.
type ReadBoundaryPolicy interface {
	ReadBoundary(ctx context.Context, origin Origin, family, action string) *ReadBoundary
}

// ReadBoundary implements ReadBoundaryPolicy at the Project tier for fs reads,
// fs move, edit, write and delete (each works in the folder that was checked),
// artifacts and review changesets, and the browser (which reads pages that may
// be local files).
func (p TierPolicy) ReadBoundary(ctx context.Context, origin Origin, family, action string) *ReadBoundary {
	switch {
	case family == "fs" && (ActionClass(family, action) == ActionRead || action == "move" || action == "edit" || action == "write" || action == "delete"), family == "artifact", family == "browser",
		family == "dag" && (action == "review_publish" || action == "review_show" || action == "run_artifacts_publish"):
		return p.projectReadBoundary(ctx, origin, family)
	}
	return nil
}

// CheckProjectRead applies the call's Project-tier read boundary and records
// the same typed refusal used by filesystem reads. A nil boundary means the
// caller is outside Project tier, so its behavior is unchanged.
func CheckProjectRead(ctx context.Context, module, action, path string) error {
	boundary := ReadBoundaryFrom(ctx)
	if boundary == nil {
		return nil
	}
	verdict := boundary.Check(path)
	if verdict.Allowed {
		return nil
	}
	return RefuseProjectRead(ctx, module, action, verdict)
}

// RefuseProjectRead records and returns a typed boundary refusal, including a
// decision made while confirming an opened file handle.
func RefuseProjectRead(ctx context.Context, module, action string, verdict ReadVerdict) error {
	slog.InfoContext(ctx, "tool read refused by the project read boundary", append([]any{"module", module,
		"action", action, "operation_id", string(ExecutionContextFrom(ctx).OperationID), "decision", "refused",
		"receipt", true}, verdict.Attrs()...)...)
	return &readBoundaryError{verdict: verdict}
}

type readBoundaryError struct{ verdict ReadVerdict }

func (e *readBoundaryError) Error() string {
	return CodeToolTierDenied + ": " + e.verdict.RefusalText("fs")
}

func (e *readBoundaryError) ToolFailureEvidence() *Failure {
	return &Failure{Kind: FailureRefused, Cause: seam.Cause{Code: seam.Code(CodeToolTierDenied),
		Source: "internal/tools", Type: "project_read_boundary_refused", Detail: e.Error()},
		ReadPathClass: e.verdict.PathClass, ReadRule: e.verdict.Rule, ReadCause: e.verdict.Cause}
}

type readBoundaryKey struct{}

// WithReadBoundary carries the call's read boundary to its handler.
func WithReadBoundary(ctx context.Context, boundary *ReadBoundary) context.Context {
	return context.WithValue(ctx, readBoundaryKey{}, boundary)
}

// ReadBoundaryFrom returns the call's read boundary, or nil when the call has
// none (any tier but Project).
func ReadBoundaryFrom(ctx context.Context) *ReadBoundary {
	boundary, _ := ctx.Value(readBoundaryKey{}).(*ReadBoundary)
	return boundary
}

// RefusalReason names the boundary and path class in the typed tool error.
func (v ReadVerdict) RefusalReason() string {
	return v.Reason + " (" + v.Rule + ", " + v.PathClass + ")"
}

// RefusalText is RefusalReason and what the agent or the operator can do.
func (v ReadVerdict) RefusalText(family string) string {
	return v.RefusalReason() + ". " + readRefusalAdvice(family, v.Reason)
}

// Renewed is the same boundary with nothing remembered about the disk, for a
// decision made after the call that built it.
func (b *ReadBoundary) Renewed() *ReadBoundary {
	return &ReadBoundary{folders: b.folders, credentials: b.credentials, base: b.base, enrolledErr: b.enrolledErr,
		stats: map[string]os.FileInfo{}}
}

// Attrs are the verdict's log fields.
func (v ReadVerdict) Attrs() []any {
	attrs := []any{"read_path_class", v.PathClass, "read_rule", v.Rule, "read_cause", v.Cause}
	if !v.Allowed {
		return append(attrs, "effect", "requested content withheld")
	}
	return append(attrs, "read_resolved_path", boundedTarget(v.Path))
}

// localFS is how the boundary reaches a path it has not opened yet: through
// the hop walk, every link proven local before it is followed, and what was
// proven opened through the walk's own handle, never by name again. Tests
// replace it to prove every reach goes this way.
var localFS = struct {
	resolve  func(string) (string, error)
	open     func(string) (*os.File, error)
	openRoot func(string) (*os.Root, error)
	stat     func(string) (fs.FileInfo, error)
	lstat    func(string) (fs.FileInfo, error)
	statAt   func(*os.Root, string) (string, fs.FileInfo, error)
	openAt   func(*os.Root, string) (*os.File, error)
}{pathid.ResolveLocal, pathid.OpenLocal, pathid.OpenRootLocal, pathid.StatLocal, pathid.LstatLocal, pathid.StatAt, pathid.OpenAt}

// Stat reads a path's metadata the way the boundary reaches every path: every
// link on the way proven local before it is followed. It decides nothing; the
// read tools use it for the metadata they read around a check.
func (b *ReadBoundary) Stat(path string) (fs.FileInfo, error) { return localFS.stat(path) }

// Lstat is Stat for the entry itself, not followed.
func (b *ReadBoundary) Lstat(path string) (fs.FileInfo, error) { return localFS.lstat(path) }

// finalPathOf names an open file; tests replace it to prove the boundary
// fails closed when the native answer errors.
var finalPathOf = pathid.FinalPath
