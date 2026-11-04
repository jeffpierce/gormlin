//go:build !windows && !darwin && !linux

package shell

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Shell is the stub on platforms without a CEF shell build. There is no
// engine to host on this platform yet, so every method reports
// ErrUnsupportedPlatform rather than silently doing nothing.
type Shell struct{}

var _ seam.PageChannel = (*Shell)(nil)

// Start always fails typed on this unsupported build.
func Start(_ context.Context, _ Options) (*Shell, error) {
	return nil, ErrUnsupportedPlatform
}

// Stop is a no-op that reports the same typed unsupported error.
func (s *Shell) Stop(_ context.Context) error {
	return ErrUnsupportedPlatform
}

// PostToPage always fails typed on a non-Windows build.
func (s *Shell) PostToPage(_ string, _ any) error {
	return ErrUnsupportedPlatform
}

// PostToPageIn fails typed on a non-Windows build.
func (s *Shell) PostToPageIn(_ seam.ModuleName, _ string, _ any) error {
	return ErrUnsupportedPlatform
}

// OnPageMessage discards handler; there is no engine to deliver from.
func (s *Shell) OnPageMessage(_ func(kind string, raw json.RawMessage)) {}

// OnNavigationCompleted discards handler; there is no engine to navigate.
func (s *Shell) OnNavigationCompleted(_ func(url string)) {}

// Done is nil because Start cannot create a shell on this platform.
func (s *Shell) Done() <-chan struct{} { return nil }

func (s *Shell) Err() error { return ErrUnsupportedPlatform }
