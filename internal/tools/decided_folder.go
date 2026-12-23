package tools

import (
	"context"
	"log/slog"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// decidedFolder is the folder a command was decided to run in. A command is
// started by path, so the folder is compared again right before the start.
type decidedFolder struct {
	raw, path string
	roots     []string
	info      os.FileInfo
}

type decidedFolderKey struct{}

func decideFolder(ctx context.Context, raw string, roots []string) (context.Context, *decidedFolder) {
	folder := &decidedFolder{raw: raw, roots: roots, path: scopePath(raw, roots)}
	folder.info = folderIdentity(folder.path)
	return context.WithValue(ctx, decidedFolderKey{}, folder), folder
}

func folderIdentity(path string) os.FileInfo {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	os.SameFile(info, info) // Windows reads the identity by path when it is first asked for: ask now
	return info
}

// check refuses a start in another folder than the decided one.
func (f *decidedFolder) check(ctx context.Context) error {
	now := scopePath(f.raw, f.roots)
	if now == f.path && (f.info == nil || sameEntry(f.info, folderIdentity(now))) {
		return nil
	}
	slog.InfoContext(ctx, "command not started: its folder was replaced since the permission decision", "module", "tools",
		"receipt", true, "decision", "refused", "read_path_class", ReadPathReplaced, "cause", notTheDecidedPlace,
		"decided_path", boundedTarget(f.path), "path", boundedTarget(now), "effect", "no process created")
	return seam.TypedError{Code: CodeToolPermissionDenied, Phase: seam.PhaseValidation, Presentation: seam.PresentationUserAction,
		Message: "The working folder " + quoted(f.raw) + readReplacedWords + " (" + ReadPathReplaced + "). The command was not started. " +
			readRefusalAdvice("exec", readReplacedWords),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools", Type: "exec_workdir_replaced"}}
}

// decidedScopes are the rule scopes of a call whose place was recorded, nil
// for any other call.
func decidedScopes(ctx context.Context, resource Resource, roots []string) []string {
	var paths []string
	switch resource.Kind {
	case "process":
		folder, ok := ctx.Value(decidedFolderKey{}).(*decidedFolder)
		if !ok {
			return nil
		}
		paths = []string{folder.path}
	case "path":
		boundary := ReadBoundaryFrom(ctx)
		if boundary == nil {
			if place := walkCallFrom(ctx).placeOf(lexicalScope(resource.Primary, roots)); place != nil {
				return []string{"path:" + place.path}
			}
			return nil
		}
		if len(boundary.places()) == 0 {
			return nil
		}
		paths = boundary.decidedPaths(resource.Primary, roots)
		if resource.Secondary != "" {
			paths = append(paths, boundary.decidedPaths(resource.Secondary, roots)...)
		}
	}
	var scopes []string
	for _, path := range paths {
		if strings.TrimSpace(path) != "" {
			scopes = append(scopes, "path:"+path)
		}
	}
	return scopes
}

// allowedAgain has the call's boundary repeat the permission decision that was
// just made, on the same recorded paths. An Ask the operator answered stands
// only for the rule it was asked by.
func allowedAgain(ctx context.Context, authority PermissionAuthority, execution ExecutionContext, req toolperm.Request, decided toolperm.Verdict) {
	if call := walkCallFrom(ctx); call != nil && decided.Outcome == toolperm.Ask {
		call.answered = append(call.answered, decided)
	}
	boundary := ReadBoundaryFrom(ctx)
	if boundary == nil {
		return
	}
	boundary.again = append(boundary.again, func() bool {
		live := inheritedVerdict(ctx, execution, authority, req, authority.Evaluate(req))
		return live.Outcome == toolperm.Allow || sameAsk(live, decided)
	})
}

func sameAsk(a, b toolperm.Verdict) bool {
	return a.Outcome == toolperm.Ask && b.Outcome == toolperm.Ask && a.Source == b.Source && a.RuleKey == b.RuleKey
}

// answeredInCall reports an Ask by a rule the operator already answered with
// yes for this list or search.
func answeredInCall(ctx context.Context, verdict toolperm.Verdict) bool {
	call := walkCallFrom(ctx)
	return call != nil && call.answeredYes(verdict)
}
