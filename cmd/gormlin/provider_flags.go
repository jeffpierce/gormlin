package main

import (
	"flag"
	"fmt"
	"path/filepath"
)

func registerProviderFlags(fs *flag.FlagSet, flags *cliFlags) {
	fs.StringVar(&flags.codexExecutable, "codex-executable", "", "optional literal absolute Codex executable hint for importing a legacy provider profile")
}

func validateProviderFlags(flags cliFlags) error {
	if flags.dumpTranscript && flags.debugSet {
		return fmt.Errorf("--dump-transcript does not accept configuration writes")
	}
	if flags.codexExecutable != "" && (!filepath.IsAbs(flags.codexExecutable) || containsControlOrShellExpansion(flags.codexExecutable)) {
		return fmt.Errorf("--codex-executable must be a literal absolute path")
	}
	return nil
}

func containsControlOrShellExpansion(value string) bool {
	for _, r := range value {
		if r == '\r' || r == '\n' || r == 0 || r == '{' || r == '}' || r == '%' || r == '$' {
			return true
		}
	}
	return false
}
