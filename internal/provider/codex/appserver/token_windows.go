package appserver

import (
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"golang.org/x/sys/windows"
)

// codexToken is the token Gormlin starts Codex with. Codex runs a Project
// turn's commands in app containers of its own, made from the token it runs
// with; with this one they cannot read the user's environment variables in the
// registry (sandbox.CloseUserKeys). Codex itself is no app container and still
// can. It is 0, Gormlin's own token, when Windows cannot make it; Project
// turns are then refused before they reach Codex.
var codexToken = sync.OnceValue(func() windows.Token {
	token, err := sandbox.ProjectToken()
	if err != nil {
		slog.Warn("Codex starts with Gormlin's own token", "module", "provider.codex", "receipt", true, "cause", err.Error(),
			"effect", "Project-mode Codex turns are refused")
		return 0
	}
	return token
})
