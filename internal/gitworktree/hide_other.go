//go:build !windows

package gitworktree

import "github.com/jeffpierce/gormlin/internal/procspawn"

func hide(*procspawn.Cmd) {}
