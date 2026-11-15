//go:build linux

package signinterminal

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
)

var ErrUnavailable = errors.New("no supported visible terminal found")

type candidate struct {
	name string
	args []string
}

// argv keeps each shell path an argument, not terminal-specific shell text.
func candidates(path string) []candidate {
	return []candidate{
		{"x-terminal-emulator", []string{"-e", "/bin/sh", path}},
		{"gnome-terminal", []string{"--", "/bin/sh", path}},
		{"konsole", []string{"-e", "/bin/sh", path}},
		{"xfce4-terminal", []string{"--disable-server", "-x", "/bin/sh", path}},
		{"xterm", []string{"-e", "/bin/sh", path}},
	}
}

// Launch hands an independent interactive session to a visible terminal. The
// request context gates launch but must not kill the operator's login on return.
// Start acknowledges process creation, never authentication or window readiness.
func Launch(ctx context.Context, body string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := Script(body)
	if err != nil {
		return err
	}
	var failures []error
	for _, item := range candidates(path) {
		executable, err := exec.LookPath(item.name)
		if err != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			Remove(path)
			return err
		}
		command := exec.Command(executable, item.args...)
		if err := command.Start(); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", item.name, err))
			continue
		}
		go func() { _ = command.Wait() }()
		return nil
	}
	Remove(path)
	if len(failures) != 0 {
		return errors.Join(failures...)
	}
	return ErrUnavailable
}
