//go:build !windows

package workspace

import "github.com/jeffpierce/gormlin/internal/procspawn"

func configureProbeProcess(_ *procspawn.Cmd) {}
