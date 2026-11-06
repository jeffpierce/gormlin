//go:build !windows

package ms365mcp

import "github.com/jeffpierce/gormlin/internal/procspawn"

func hide(*procspawn.Cmd) {}
