package main

import (
	"context"
	"errors"

	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// boundDocumentURL names the committed URL of the tab this browser action is
// bound to (beginBrowserAgentAction's target binding), never whichever tab is
// active when it is asked: the Project read boundary checks the document the
// action actually reads. An action with no binding, or whose bound tab or
// browser generation is gone, cannot name its document.
func (b *browserWiring) boundDocumentURL(ctx context.Context) (string, error) {
	binding, ok := browserTargetFromContext(ctx)
	if !ok {
		return "", errors.New("browser: this action is not bound to a tab")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if binding.generation != b.generation {
		return "", errors.New("browser: the browser this action was bound to was replaced")
	}
	tab := b.tabs[binding.handle]
	if tab == nil {
		return "", errors.New("browser: the tab this action was bound to is gone")
	}
	return tab.URL, nil
}

// documentURL names the URL of the document this run's own headless browser
// shows, as its renderer reports it. The surface is one browser, so the read
// is bound to it by construction.
func (s *headlessSurface) documentURL(ctx context.Context) (string, error) {
	value, _, err := s.nativeRead(quietNativeReads(ctx), nil, `String(location.href)`)
	return value, err
}

// boundDocument uses Chromium's main-frame identity for the bound CEF
// browser. No page script participates in the capture decision.
func (a *cefBrowserHost) boundDocument(ctx context.Context) (browsertools.DocumentIdentity, error) {
	binding, ok := browserTargetFromContext(ctx)
	if !ok {
		return browsertools.DocumentIdentity{}, errors.New("browser: this capture is not bound to a tab")
	}
	doc, err := a.host.ReadCaptureDocument(ctx, binding.handle)
	return browsertools.DocumentIdentity{URL: doc.URL, Document: doc.ID}, err
}

func (s *headlessSurface) pageDocument(ctx context.Context) (browsertools.DocumentIdentity, error) {
	if err := s.alive(); err != nil {
		return browsertools.DocumentIdentity{}, err
	}
	doc, err := s.session.ReadCaptureDocument(ctx)
	return browsertools.DocumentIdentity{URL: doc.URL, Document: doc.ID}, err
}
