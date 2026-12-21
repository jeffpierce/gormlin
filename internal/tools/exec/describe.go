package exec

import (
	"encoding/json"
	"fmt"
	"runtime"
)

func execDescription() string {
	base := "Run a command in the workspace. Without args, command is a script for the default runtime. "
	switch runtime.GOOS {
	case "windows":
		base += "On Windows that is pwsh: write PowerShell directly, for example: Write-Output 'ready'; for ($i = 0; $i -lt 3; $i++) { Write-Output $i }. Do not wrap it in another powershell/pwsh -Command; the outer runtime re-expands variables and quotes first. Processes the command leaves running belong to this job and are stopped when it is cancelled; a foreground call whose root exited while they still run returns root_exited_descendants_running and names them. To start a long-lived app on its own, use Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{CommandLine='\"C:\\path\\app.exe\" args'}, not Start-Process. "
	case "darwin":
		base += "On macOS that is POSIX sh. "
	case "linux":
		base += "On Linux that is POSIX sh. "
	default:
		base += "Script mode uses this host's runtime. "
	}
	return base + "To run an executable directly, put it in command and its arguments in a nonempty args array; runtime is then ignored. Foreground runs have no time limit unless you set timeout_seconds. background=true starts a retained job and returns a job receipt (job_id, job_attempt_id, job_state) at once. Background jobs ignore timeout_seconds and keep running after this turn until they end or you cancel them with the jobs tool. When one ends, its result is delivered to this conversation as a job result. Check jobs status and output before reporting a job running or finished. Background commands are separate from the Jobs system (dag)."
}

func execInputSchema() json.RawMessage {
	runtimeDescription := "Script-mode interpreter; the default is POSIX sh."
	if runtime.GOOS == "windows" {
		runtimeDescription = "Script-mode interpreter: pwsh (default), cmd, bash or wsl."
	}
	return json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"command":{"type":"string","description":"Script text when args is absent or empty; executable name or path when args is nonempty."},"args":{"type":"array","items":{"type":"string"},"description":"Nonempty: run command directly with these arguments, without a shell. Empty or omitted: script mode."},"runtime":{"type":"string","description":%q},"workdir":{"type":"string"},"timeout_seconds":{"type":"integer","minimum":1,"description":"Foreground time limit in seconds. Background jobs ignore it."},"background":{"type":"boolean","description":"Run as a background command and return a job receipt; check it with jobs status."}},"required":["command"],"additionalProperties":false}`, runtimeDescription))
}
