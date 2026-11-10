package main

import (
	"flag"
	"fmt"
	"path/filepath"
	"regexp"
)

func registerProviderFlags(fs *flag.FlagSet, flags *cliFlags) {
	fs.StringVar(&flags.codexExecutable, "codex-executable", "", "optional literal absolute Codex executable hint for importing a legacy provider profile")
	fs.StringVar(&flags.testDecisionDigest, "test-decision-model-digest", "",
		"test and witness only: pin the decision model (jeffrpierce/gormlin-router:4b-q4_k_m) to this sha256:<64 hex> manifest digest instead of the built-in one; receipts say digest_source=launch_flag_test_only")
}

var decisionDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func validateProviderFlags(flags cliFlags) error {
	if flags.dumpTranscript && flags.debugSet {
		return fmt.Errorf("--dump-transcript does not accept configuration writes")
	}
	if flags.codexExecutable != "" && (!filepath.IsAbs(flags.codexExecutable) || containsControlOrShellExpansion(flags.codexExecutable)) {
		return fmt.Errorf("--codex-executable must be a literal absolute path")
	}
	if flags.testDecisionDigest != "" && !decisionDigestPattern.MatchString(flags.testDecisionDigest) {
		return fmt.Errorf("--test-decision-model-digest must be sha256: followed by 64 lowercase hex digits, got %q", flags.testDecisionDigest)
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
