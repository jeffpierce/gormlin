//go:build windows

package appserver

import "github.com/jeffpierce/gormlin/internal/procspawn"

func checkProcessTreeSupport(required bool) error {
	return nil
}

func attachProcessTree(cmd *procspawn.Cmd, required bool) (processTree, error) {
	if required {
		return nil, &processTreeError{cause: "managed_launch_required"}
	}
	return nil, nil
}
