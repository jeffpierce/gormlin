//go:build !windows && !unix

package appserver

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/procspawn"
)

func checkProcessTreeSupport(required bool) error {
	if required {
		return &processTreeError{cause: "containment_unsupported"}
	}
	return nil
}

func attachProcessTree(cmd *procspawn.Cmd, required bool) (processTree, error) {
	if required {
		return nil, &processTreeError{cause: "containment_unsupported"}
	}
	return nil, nil
}

func dialManaged(ctx context.Context, opts Options) (*Conn, error) {
	return nil, &processTreeError{cause: "containment_unsupported"}
}
