package browser

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// stoppedFiles is the last local file navigation the gate stopped. The page
// starts a navigation after the action that caused it was delivered, so the
// refusal can land after that action's result; the run's next browser call
// then reports it, once.
type stoppedFiles struct {
	mu          sync.Mutex
	operation   seam.OpaqueID
	refusal     error
	resources   int
	resourceRun seam.OpaqueID
}

// guardFileNavigation puts this action's read boundary on the bound browser
// before the action can make its page navigate; with no boundary it takes any
// earlier gate off.
func (f *Family) guardFileNavigation(ctx context.Context, action string) {
	if f.GuardFileNavigation == nil {
		return
	}
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil && !tools.HasLocalReadRules(ctx) {
		f.GuardFileNavigation(ctx, nil)
		return
	}
	operation := tools.ExecutionContextFrom(ctx).OperationID
	// The gate outlives this call: it keeps the call's identity for its log
	// lines, not its cancellation.
	gateCtx := context.WithoutCancel(ctx)
	f.GuardFileNavigation(ctx, func(url string, resource bool) (*localfile.Opened, error) {
		source := "navigation"
		if resource {
			source = "page_resource"
		}
		readCtx := gateCtx
		if boundary != nil {
			opening := boundary.Renewed()
			if path, isFile, err := tools.FileURLPath(url); isFile && err == nil && !resource {
				opening = boundary.RenewedFor(path) // the page the action was decided about
			}
			readCtx = tools.WithReadBoundary(gateCtx, opening)
		}
		file, err := f.openFileDocument(readCtx, action, source, url)
		// A blocked frame or image never cancels the main navigation.
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			f.stopped.mu.Lock()
			if resource {
				if f.stopped.resourceRun != operation {
					f.stopped.resources = 0
				}
				f.stopped.resourceRun = operation
				f.stopped.resources++
			} else {
				f.stopped.operation, f.stopped.refusal = operation, err
			}
			f.stopped.mu.Unlock()
		}
		if file == nil {
			return nil, err
		}
		return &localfile.Opened{File: file, List: func() (localfile.Listing, error) {
			return f.listFolder(readCtx, action, url, file)
		}}, err
	})
}

// takeStoppedFile returns, once, the navigation the gate stopped for this run.
func (f *Family) takeStoppedFile(ctx context.Context, action string) error {
	f.stopped.mu.Lock()
	defer f.stopped.mu.Unlock()
	operation := tools.ExecutionContextFrom(ctx).OperationID
	if f.stopped.refusal == nil || f.stopped.operation != operation {
		return nil
	}
	refusal := f.stopped.refusal
	f.stopped.refusal = nil
	if f.stopped.resourceRun == operation {
		f.stopped.resources = 0
	}
	slog.InfoContext(ctx, "browser stopped file navigation reported", "module", FamilyModule, "receipt", true,
		"action", action, "operation_id", string(operation))
	return refusal
}

// A late block is reported on this run's next successful call, not as a
// refusal of that call. No address from the blocked content crosses the gate.
func (f *Family) reportBlockedResources(ctx context.Context, action string, result *tools.ToolResult) {
	operation := tools.ExecutionContextFrom(ctx).OperationID
	f.stopped.mu.Lock()
	if f.stopped.resourceRun != operation || f.stopped.resources == 0 {
		f.stopped.mu.Unlock()
		return
	}
	count := f.stopped.resources
	f.stopped.resources = 0
	f.stopped.mu.Unlock()
	slog.InfoContext(ctx, "browser page resources blocked", "module", FamilyModule, "receipt", true, "action", action, "operation_id", operation, "blocked_count", count)
	note := fmt.Sprintf("Inside the page, %d requests were blocked by the operator's rules.", count)
	if count == 1 {
		note = "Inside the page, 1 request was blocked by the operator's rules."
	}
	result.Content += "\n\n" + note
	if len(result.Blocks) > 0 {
		result.Blocks = append(result.Blocks, tools.Block{Type: tools.BlockTypeText, Text: note})
	}
}
