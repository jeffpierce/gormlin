//go:build !windows

package exec

import "errors"

// Windows' pwsh row is not probed on other hosts; resolveUnix records it as
// not applicable. Keep the symbol available to the shared runtime table.
func probePwsh() (string, string, bool) { return "", "not applicable", false }
func launchPwshProbe(string) error      { return errors.New("not applicable") }

func choosePwshCandidate([]string, func(string) error) (string, string, bool) {
	return "", "not applicable", false
}
