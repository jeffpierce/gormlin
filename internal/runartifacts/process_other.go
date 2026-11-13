//go:build !windows

package runartifacts

import "github.com/jeffpierce/gormlin/internal/procspawn"

// hideProcess has nothing to hide where child processes get no console window.
func hideProcess(cmd *procspawn.Cmd) {}
