package main

import (
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/objects"
)

func openImageObjects(dataRoot string) (*objects.Store, error) {
	root := filepath.Join(dataRoot, "objects")
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	return &objects.Store{Root: root}, nil
}
