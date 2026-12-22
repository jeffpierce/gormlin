package review

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

// Git semantics matter on Windows: executable bits and checked-out symlinks
// may be represented in the index rather than the filesystem mode.
type FileSemantics struct {
	FileMode bool `json:"file_mode"`
	Symlinks bool `json:"symlinks"`
}

func semantics(ctx context.Context, root string) (FileSemantics, error) {
	mode, err := gitBool(ctx, root, "core.filemode")
	if err != nil {
		return FileSemantics{}, err
	}
	links, err := gitBool(ctx, root, "core.symlinks")
	return FileSemantics{FileMode: mode, Symlinks: links}, err
}
func gitBool(ctx context.Context, root, name string) (bool, error) {
	value, err := gitText(ctx, root, "config", "--type=bool", "--get", name)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return value == "true", nil
}
func readWorkingImage(ctx context.Context, root, path string, config FileSemantics) (FileImage, error) {
	image, err := workingImageContext(ctx, root, path)
	if err != nil || !image.Exists {
		return image, err
	}
	data, err := gitBytes(ctx, root, "ls-files", "--stage", "-z", "--", path)
	if err != nil {
		return FileImage{}, err
	}
	indexMode := "100644"
	if len(data) > 0 {
		entries := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
		if len(entries) != 1 {
			return FileImage{}, errors.New("review: unresolved index conflict")
		}
		header, actualPath, ok := strings.Cut(entries[0], "\t")
		fields := strings.Fields(header)
		if !ok || actualPath != path || len(fields) != 3 || fields[2] != "0" {
			return FileImage{}, errors.New("review: index does not name one exact resolved file")
		}
		indexMode = fields[0]
	}
	if image.Mode == "100644" || image.Mode == "100755" {
		if !config.FileMode && (indexMode == "100644" || indexMode == "100755") {
			image.Mode = indexMode
		}
		if !config.Symlinks && indexMode == "120000" {
			image.Mode = "120000"
		}
	}
	return image, nil
}
