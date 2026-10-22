//go:build !darwin

package main

import (
	"context"
)

func platformBootContext() context.Context   { return context.Background() }
func platformQuitRequested() <-chan struct{} { return nil }
