package review

import (
	"context"
	"errors"
	"strings"
)

func stagedImage(ctx context.Context, root, path string) (FileImage, error) {
	data, err := gitBytes(ctx, root, "ls-files", "--stage", "-z", "--", path)
	if err != nil {
		return FileImage{}, err
	}
	if len(data) == 0 {
		return FileImage{}, nil
	}
	entries := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
	if len(entries) != 1 {
		return FileImage{}, errors.New("review: unresolved staged file")
	}
	header, actual, ok := strings.Cut(entries[0], "\t")
	fields := strings.Fields(header)
	if !ok || actual != path || len(fields) != 3 || fields[2] != "0" {
		return FileImage{}, errors.New("review: staged file identity mismatch")
	}
	data, err = gitBytes(ctx, root, "cat-file", "blob", fields[1])
	if err != nil {
		return FileImage{}, err
	}
	return FileImage{Exists: true, Mode: fields[0], SHA256: digest(data), Content: data}, nil
}
