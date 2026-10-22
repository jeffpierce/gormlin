package exec

import "github.com/jeffpierce/gormlin/internal/seam"

// Observations returns the stable host facts retained by this runtime table.
// Non-applicable runtimes remain visible with their explicit platform cause.
func (t Table) Observations() []seam.ExecRuntimeObservation {
	ids := []ID{Pwsh, Cmd, Bash, WSL}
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
