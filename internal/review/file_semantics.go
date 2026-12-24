package review

import (
	"context"
	"errors"
	"os/exec"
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

// withIndexMode gives a working file the mode Git would record for it.
func withIndexMode(image, staged FileImage, config FileSemantics) FileImage {
	if !image.Exists || (image.Mode != "100644" && image.Mode != "100755") {
		return image
	}
	indexMode := "100644"
	if staged.Exists {
		indexMode = staged.Mode
	}
	if !config.FileMode && (indexMode == "100644" || indexMode == "100755") {
		image.Mode = indexMode
	}
	if !config.Symlinks && indexMode == "120000" {
		image.Mode = "120000"
	}
	return image
}
