//go:build darwin || linux

package cef

import (
	"context"
	"errors"
)

// FetchSession is the windowless web_fetch browser. Only the Windows shim
// implements it.
type FetchSession struct{}

var errFetchUnsupported = errors.New("cef: web_fetch windowless browser is implemented on Windows only")

func (h *Host) OpenFetchBrowser(ctx context.Context, url string) (*FetchSession, error) {
	return nil, errFetchUnsupported
}

func (s *FetchSession) Events() <-chan Event { return nil }

func (s *FetchSession) Eval(ctx context.Context, expression string) (string, ReadContext, error) {
	return "", ReadContext{}, errFetchUnsupported
}

func (s *FetchSession) Close(ctx context.Context) error { return errFetchUnsupported }

func (h *Host) deliverFetchEvent(ev Event) {}
