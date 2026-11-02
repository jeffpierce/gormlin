//go:build windows

package mcpclient

import (
	"syscall"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func hideConsole(command *procspawn.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// confineCommand creates the server with the declared confinement's token
// (set after hideConsole); the returned func closes the token.
func confineCommand(command *procspawn.Cmd, c seam.ChildConfinement) (func(), error) {
	if c == "" {
		return func() {}, nil
	}
	token, err := sandbox.ChildToken(c)
	if err != nil {
		return nil, err
	}
	command.SysProcAttr.Token = syscall.Token(token)
	return func() { token.Close() }, nil
}
