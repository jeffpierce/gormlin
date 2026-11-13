package exec

import (
	"runtime"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Observations returns the host facts for the runtimes this operating system
// has: the four named runtimes on Windows, the single posix-sh runtime (ID
// Bash) elsewhere. Get still names the platform cause for pwsh, cmd and wsl
// off Windows; they are not offered as settings there.
func (t Table) Observations() []seam.ExecRuntimeObservation {
	ids := []ID{Pwsh, Cmd, Bash, WSL}
	if runtime.GOOS != "windows" {
		ids = []ID{Bash}
	}
	out := make([]seam.ExecRuntimeObservation, 0, len(ids))
	for _, id := range ids {
		if resolved, ok := t.resolved[id]; ok {
			out = append(out, seam.ExecRuntimeObservation{RuntimeID: string(id), State: "resolved",
				Executable: resolved.Path, Source: string(resolved.Source)})
			continue
		}
		cause := t.unresolved[id]
		if cause == "" {
			cause = "not observed"
		}
		out = append(out, seam.ExecRuntimeObservation{RuntimeID: string(id), State: "unresolved", Cause: cause})
	}
	return out
}
