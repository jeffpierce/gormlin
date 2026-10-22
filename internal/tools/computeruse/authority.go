package computeruse

import (
	"context"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
)

type desktopAuthority interface {
	Execute(context.Context, desktop.Owner, <-chan struct{}, desktop.Request) (desktop.Response, error)
	Status() desktop.State
}
