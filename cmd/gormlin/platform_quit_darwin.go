//go:build darwin

package main

import (
	"context"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func platformBootContext() context.Context   { return cef.ApplicationContext() }
func platformQuitRequested() <-chan struct{} { return platformBootContext().Done() }
