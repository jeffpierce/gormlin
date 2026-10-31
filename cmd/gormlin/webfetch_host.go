package main

// webfetch_host.go -- adapts cef.Host's windowless fetch browser to the
// web_fetch tool's Opener port. The tool owns every bound; this file only
// translates browser events and runs the shared DOM text reader.

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/webfetch"
)

type cefFetchOpener struct {
	host *cef.Host
	log  *slog.Logger
}

func (o cefFetchOpener) Open(ctx context.Context, url string) (webfetch.Session, error) {
	session, err := o.host.OpenFetchBrowser(ctx, url)
	if err != nil {
		return nil, err
	}
	s := &cefFetchSession{session: session, out: make(chan webfetch.Event, 16), done: make(chan struct{}), log: o.log}
	go s.pump()
	return s, nil
}

type cefFetchSession struct {
	session *cef.FetchSession
	out     chan webfetch.Event
	done    chan struct{}
	log     *slog.Logger
}

// pump translates browser events until the browser is destroyed or Close
// returns, whichever comes first.
func (s *cefFetchSession) pump() {
	for {
		select {
		case ev := <-s.session.Events():
			var kind webfetch.EventKind
			switch ev.Kind {
			case cef.EventFetchLoadEnd:
				kind = webfetch.EventLoadEnd
			case cef.EventFetchLoadError:
				kind = webfetch.EventLoadError
			case cef.EventFetchDownload:
				kind = webfetch.EventDownload
			case cef.EventFetchPopup:
				kind = webfetch.EventPopup
			case cef.EventFetchRenderGone:
				kind = webfetch.EventRenderGone
			case cef.EventFetchClosed:
				return
			default:
				continue
			}
			select {
			case s.out <- webfetch.Event{Kind: kind, Aux: ev.FetchAux}:
			default:
				s.log.Warn("web_fetch event dropped", "module", "web_fetch", "kind", ev.Kind.String(), "cause", "tool event buffer full")
			}
		case <-s.done:
			return
		}
	}
}

func (s *cefFetchSession) Events() <-chan webfetch.Event { return s.out }

func (s *cefFetchSession) Read(ctx context.Context) (webfetch.Page, error) {
	eval := func(ctx context.Context, _ *seam.BrowserReadContext, expression string) (string, seam.BrowserReadContext, error) {
		return s.session.Eval(ctx, expression)
	}
	page, err := dom.NativeReadPage(ctx, eval, "text", nil)
	if err != nil {
		return webfetch.Page{}, err
	}
	return webfetch.Page{URL: page.URL, Title: page.Title, Text: page.Text,
		Truncated: page.Truncated, TruncationReasons: page.TruncationReasons}, nil
}

func (s *cefFetchSession) Close(ctx context.Context) error {
	err := s.session.Close(ctx)
	close(s.done)
	return err
}
