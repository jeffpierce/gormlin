//go:build !windows

package review

import "github.com/jeffpierce/gormlin/internal/procspawn"

func hideProcess(cmd *procspawn.Cmd) {}
