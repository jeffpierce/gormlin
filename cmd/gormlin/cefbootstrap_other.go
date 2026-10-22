//go:build !linux

package main

import cef "github.com/jeffpierce/gormlin/internal/browser/cef"

func bootstrapCEF(releaseDir string) (int, error) { return cef.Bootstrap(releaseDir) }
