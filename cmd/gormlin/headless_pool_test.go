package main

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Visible-profile authority: only child work origins (spawned children, DAG
// workers) go headless; interactive, MCP, root and wake runs keep the
// operator's browser.
func TestUsesHeadlessBrowser(t *testing.T) {
	origin := func(kind string) tools.ExecutionContext {
		return tools.ExecutionContext{AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: kind}}}
	}
	cases := map[string]struct {
		execution tools.ExecutionContext
		want      bool
	}{
		"child":       {origin("child"), true},
		"wake":        {origin("wake"), false},
		"interactive": {tools.ExecutionContext{AcceptedOrigin: &seam.AcceptedOrigin{Kind: "local-gui"}}, false},
		"mcp face":    {tools.ExecutionContext{}, false},
	}
	for name, c := range cases {
		if got := usesHeadlessBrowser(c.execution); got != c.want {
			t.Errorf("%s: headless=%v, want %v", name, got, c.want)
		}
	}
}
