package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func readFileConfig(dataRoot string) (fileConfig, bool, error) {
	path := filepath.Join(dataRoot, "gormlin.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileConfig{inputDigest: "absent"}, false, nil
	}
	if err != nil {
		return fileConfig{}, false, fmt.Errorf("config: read %s: %w", path, err)
	}
	file := decodeFileConfig(data)
	file.inputDigest = digestBytes(data)
	return file, true, nil
}
