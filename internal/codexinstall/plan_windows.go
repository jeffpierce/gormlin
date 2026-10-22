//go:build windows

package codexinstall

import (
	"errors"
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const windowsInstallerURL = "https://chatgpt.com/codex/install.ps1"

func defaultPlan(_ seam.OpaqueID) (seam.JobProcessSpec, string, error) {
	home, env, err := installerEnvironment()
	if err != nil {
		return seam.JobProcessSpec{}, "", err
	}
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		powershell, err = exec.LookPath("pwsh.exe")
	}
	if err != nil {
		return seam.JobProcessSpec{}, "", errors.New("PowerShell unavailable")
	}
	command := "$env:CODEX_NON_INTERACTIVE='1'; " +
		"Invoke-Expression (Invoke-WebRequest -UseBasicParsing -Uri '" + windowsInstallerURL + "').Content"
	return seam.JobProcessSpec{Executable: powershell,
		Args: []string{"-NoProfile", "-NonInteractive", "-Command", command}, Env: env, Workdir: home}, "", nil
}
