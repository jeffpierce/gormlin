package exec

import (
	"encoding/json"
	"fmt"
	"runtime"
)

func execDescription() string {
	base := "Run a command in the workspace. With args omitted or empty, command is script text executed by the host's default runtime. "
	switch runtime.GOOS {
	case "windows":
		base += "Windows defaults to pwsh. Write the script directly, for example: Write-Output 'ready'; for ($i = 0; $i -lt 3; $i++) { Write-Output $i }. Do not add another powershell/pwsh -Command wrapper merely to select PowerShell: the outer runtime can expand variables and quotes before the nested shell receives them. Processes the command leaves running stay attached to this job and are stopped if the job is cancelled (a foreground call whose root has exited returns with condition root_exited_descendants_running and names them); to start a long-lived app independently use Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{CommandLine='\"C:\\path\\app.exe\" args'}, not Start-Process. "
	case "darwin":
		base += "macOS defaults to POSIX sh; put the script directly in command. "
	case "linux":
		base += "Linux defaults to POSIX sh; put the script directly in command. "
	default:
		base += "Script mode uses the runtime resolved for this host; put the script directly in command. "
	}
	return base + "When intentionally invoking another shell or executable directly, put its executable name or path in command and its arguments in a nonempty args array; runtime is then ignored. Foreground runs have no time limit unless you set timeout_seconds; they end when the command finishes or is stopped. background=true admits an independent retained background exec command with no implicit deadline; this is separate from the Jobs system (dag action=spec_submit); timeout_seconds is unsupported in background mode. A returned job receipt reports admission, not proof that the process is running or succeeded. Report its actual job.state. Use jobs status with the returned job_id and job_attempt_id before claiming running or completion; inspect output and terminal outcome before claiming success. Use jobs to explicitly cancel; tool cancellation, turn completion and tab detach do not stop an admitted job."
}

func execInputSchema() json.RawMessage {
	runtimeDescription := "Interpreter for script mode. On macOS and Linux, the default is POSIX sh; put the script directly in command."
	if runtime.GOOS == "windows" {
		runtimeDescription = "Interpreter for script mode, such as pwsh, cmd, bash, or wsl. Windows defaults to pwsh. Put the script directly in command."
	}
	return json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"command":{"type":"string","description":"Script text when args is absent or empty; executable name or path when args is nonempty."},"args":{"type":"array","items":{"type":"string"},"description":"A nonempty array invokes the executable named by command directly, without an outer shell; runtime is ignored. An empty array still selects script mode."},"runtime":{"type":"string","description":%q},"workdir":{"type":"string"},"timeout_seconds":{"type":"integer","minimum":1},"background":{"type":"boolean","description":"Admit a retained independent background exec command, separate from the Jobs system. The returned state is authoritative; accepted does not mean running."}},"required":["command"],"additionalProperties":false}`, runtimeDescription))
}
