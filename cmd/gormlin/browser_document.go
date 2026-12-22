package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// boundDocument names the document of the tab this browser action is bound to
// (beginBrowserAgentAction's target binding), never whichever tab is active
// when it is asked. The answer is the browser process's own; no page script
// takes part. An action with no binding cannot name its document.
func (a *cefBrowserHost) boundDocument(ctx context.Context) (browsertools.DocumentIdentity, error) {
	binding, ok := browserTargetFromContext(ctx)
	if !ok {
		return browsertools.DocumentIdentity{}, errors.New("browser: this action is not bound to a tab")
	}
	doc, err := a.host.ReadCaptureDocument(ctx, binding.handle)
	return documentIdentity(doc), err
}

// pageDocument names the document this run's own headless browser shows.
func (s *headlessSurface) pageDocument(ctx context.Context) (browsertools.DocumentIdentity, error) {
	if err := s.alive(); err != nil {
		return browsertools.DocumentIdentity{}, err
	}
	doc, err := s.session.ReadCaptureDocument(ctx)
	return documentIdentity(doc), err
}

func documentIdentity(doc cef.CaptureDocument) browsertools.DocumentIdentity {
	identity := browsertools.DocumentIdentity{URL: doc.URL, Document: doc.ID, Files: doc.Files, FileRun: doc.FileRun, ObservedAt: doc.ObservedAt}
	for _, file := range doc.Replaced {
		identity.Replaced = append(identity.Replaced, browsertools.ReplacedFile{URL: file.URL, Run: file.Run, At: file.At})
	}
	return identity
}

// guardFileNavigation puts a Project-mode action's gate on the tab it drives.
// The person's browser is never held to an agent's boundary: the gate ends
// with the operation, and as soon as the person acts or has the input back.
func (b *browserWiring) guardFileNavigation(ctx context.Context, gate func(url string, resource bool) (*localfile.Opened, error)) {
	binding, ok := browserTargetFromContext(ctx)
	if !ok {
		return
	}
	if gate == nil {
		b.adapter.host.SetFileNavigationGate(binding.handle, "", nil)
		return
	}
	execution, epoch := tools.ExecutionContextFrom(ctx), b.fileGateEpoch.Load()
	b.adapter.host.SetFileNavigationGate(binding.handle, string(execution.OperationID), func(url string, resource bool) (*localfile.Opened, error) {
		select {
		case <-execution.OperationDone:
			return nil, nil
		default:
		}
		if b.fileGateEpoch.Load() != epoch {
			return nil, nil
		}
		return gate(url, resource)
	})
}

// guardFileNavigation gates this run's own browser, which nobody else uses.
func (s *headlessSurface) guardFileNavigation(ctx context.Context, gate func(url string, resource bool) (*localfile.Opened, error)) {
	s.session.SetFileNavigationGate(string(tools.ExecutionContextFrom(ctx).OperationID), gate)
}
