//go:build !windows

package mcpclient

import "github.com/jeffpierce/gormlin/internal/procspawn"

func hideConsole(*procspawn.Cmd) {}
