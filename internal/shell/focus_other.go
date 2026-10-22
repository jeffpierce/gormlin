//go:build !windows && !darwin && !linux

package shell

import "context"

func (s *Shell) FocusAddress(context.Context) error { return ErrUnsupportedPlatform }
