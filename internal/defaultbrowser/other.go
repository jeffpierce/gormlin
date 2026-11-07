//go:build !windows && !linux && !(darwin && cgo)

package defaultbrowser

import (
	"context"
	"errors"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errUnsupported = errors.New("defaultbrowser: this host has no default-browser facility")

func Register(executable, dataRoot string) (Registration, error) {
	return Registration{}, errUnsupported
}

func Unregister() error { return nil }

func Read(ctx context.Context) State {
	state := newState(runtime.GOOS, seam.DefaultBrowserNone)
	state.Cause = "unsupported_platform"
	return state
}

func MakeDefault(ctx context.Context) (string, error) { return "", errUnsupported }

// InstallNativeHandlers is the macOS Apple event hook; a build without cgo has none.
func InstallNativeHandlers() {}
