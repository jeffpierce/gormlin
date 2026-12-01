package artifactsvc

import (
	"fmt"
	"os/exec"
)

// Launcher hands a written file to the operating system. Both calls start the
// OS handler and return; they do not wait for the app to exit (Explorer's
// /select returns a nonzero status even when it worked), so the only failure
// they can report is that the handler could not be started.
type Launcher interface {
	Open(path string) error
	Reveal(path string) error
}

type execLauncher struct{}

func (execLauncher) Open(path string) error   { return start(openCommand(path)) }
func (execLauncher) Reveal(path string) error { return start(revealCommand(path)) }

func start(cmd *exec.Cmd, err error) error {
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	go cmd.Wait() // reap the child; the exit status carries no meaning for a shell handoff
	return nil
}
