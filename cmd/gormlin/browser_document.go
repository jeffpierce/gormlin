package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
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

// boundDocument reads, from the bound tab's page itself, which document its
// main frame shows: the URL and the script context the renderer created for
// that document alone. A screenshot reads it before and after the capture, so
// a document that replaced the page while it was captured is caught even when
// the host's record of the tab's URL has not caught up.
func (a *cefBrowserHost) boundDocument(ctx context.Context) (browsertools.DocumentIdentity, error) {
	value, read, err := a.nativeRead(quietNativeReads(ctx), nil, `String(location.href)`)
	return documentIdentity(value, read, err)
}

// pageDocument is boundDocument for this run's own headless browser.
func (s *headlessSurface) pageDocument(ctx context.Context) (browsertools.DocumentIdentity, error) {
	value, read, err := s.nativeRead(quietNativeReads(ctx), nil, `String(location.href)`)
	return documentIdentity(value, read, err)
}

func documentIdentity(value string, read seam.BrowserReadContext, err error) (browsertools.DocumentIdentity, error) {
	if err != nil {
		return browsertools.DocumentIdentity{}, err
	}
	if !read.Valid() {
		return browsertools.DocumentIdentity{}, errors.New("browser: the page did not name the script context of its document")
	}
	return browsertools.DocumentIdentity{URL: value, Document: strconv.FormatInt(read.BrowserID, 10) + "/" + read.FrameID + "/" +
		read.RendererID + "/" + read.ContextID}, nil
}
