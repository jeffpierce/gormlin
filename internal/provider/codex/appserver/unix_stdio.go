//go:build unix

package appserver

import (
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"os"
)

// Own the parent pipe ends explicitly. exec.Cmd.Wait must not close stderr
// before the private tail reader has consumed the child's final buffered cause.
func startUnixStdio(cmd *procspawn.Cmd) (stdin, stdout, stderr *os.File, err error) {
	childIn, parentIn, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, &processTreeError{cause: "stdin_pipe", err: err}
	}
	parentOut, childOut, err := os.Pipe()
	if err != nil {
		_ = childIn.Close()
		_ = parentIn.Close()
		return nil, nil, nil, &processTreeError{cause: "stdout_pipe", err: err}
	}
	parentErr, childErr, err := os.Pipe()
	if err != nil {
		for _, pipe := range []*os.File{childIn, parentIn, parentOut, childOut} {
			_ = pipe.Close()
		}
		return nil, nil, nil, &processTreeError{cause: "stderr_pipe", err: err}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = childIn, childOut, childErr
	startErr := cmd.Start()
	for _, pipe := range []*os.File{childIn, childOut, childErr} {
		_ = pipe.Close()
	}
	if startErr != nil {
		for _, pipe := range []*os.File{parentIn, parentOut, parentErr} {
			_ = pipe.Close()
		}
		return nil, nil, nil, &processTreeError{cause: "process_start", err: startErr}
	}
	return parentIn, parentOut, parentErr, nil
}
