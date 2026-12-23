package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The native read renderer treats this prefix as data, never as JS. An empty
// selector asks only for the context, without entering the page.
const selectorProbe = "gormlin:selector:"

func (d cefDOM) BatchProbe(ctx context.Context, expected *seam.BrowserReadContext, selector string) (string, seam.BrowserReadContext, error) {
	return d.hostAdapter.nativeRead(ctx, expected, selectorProbe+selector)
}

func (d headlessDOM) BatchProbe(ctx context.Context, expected *seam.BrowserReadContext, selector string) (string, seam.BrowserReadContext, error) {
	return d.surface.nativeRead(ctx, expected, selectorProbe+selector)
}
