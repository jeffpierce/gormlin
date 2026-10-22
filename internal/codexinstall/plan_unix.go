//go:build unix

package codexinstall

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const posixInstallerURL = "https://chatgpt.com/codex/install.sh"

func defaultPlan(id seam.OpaqueID) (seam.JobProcessSpec, string, error) {
	home, env, err := installerEnvironment()
	if err != nil {
		return seam.JobProcessSpec{}, "", err
	}
	shell, err := exec.LookPath("sh")
	if err != nil {
		return seam.JobProcessSpec{}, "", errors.New("POSIX shell unavailable")
	}
	tempFile := filepath.Join(os.TempDir(), "gormlin-codex-install-"+string(id)+".sh")
	command := fmt.Sprintf("set -eu; installer=%s; trap 'rm -f \"$installer\"' EXIT; "+
		"if command -v curl >/dev/null 2>&1; then curl -fsSL %s -o \"$installer\"; "+
		"elif command -v wget >/dev/null 2>&1; then wget -q -O \"$installer\" %s; "+
		"else exit 127; fi; CODEX_NON_INTERACTIVE=1 sh \"$installer\"",
		shellQuote(tempFile), shellQuote(posixInstallerURL), shellQuote(posixInstallerURL))
	return seam.JobProcessSpec{Executable: shell, Args: []string{"-c", command}, Env: env, Workdir: home}, tempFile, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
