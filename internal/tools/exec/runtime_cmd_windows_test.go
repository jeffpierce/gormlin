//go:build windows

package exec

import (
	"context"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCmdRuntimePreservesQuotedChildArguments(t *testing.T) {
	if _, err := osexec.LookPath("python.exe"); err != nil {
		t.Skip("python.exe is not on PATH")
	}
	w := newWinWorld(t)
	if err := os.WriteFile(filepath.Join(w.ws, "dump_argv.py"), []byte("import json,sys; print(json.dumps(sys.argv[1:]))"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, command, want string }{
		{"python code", `python -c "print('a b')"`, "a b"},
		{"raw argv witness", `python dump_argv.py "one two" "a b" "" "three four"`, `["one two", "a b", "", "three four"]`},
		{"multiple arguments", `python -c "import json,sys; print(json.dumps(sys.argv[1:]))" "one two" "a b" "" "three four"`, `["one two", "a b", "", "three four"]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			params := Params{Command: tt.command, Runtime: "cmd", Workdir: w.ws}
			out, code := w.launchParams(t, params)
			if code != 0 || strings.TrimSpace(out) != tt.want {
				t.Errorf("job exit=%d, child output=%q, want %q", code, out, tt.want)
			}
			ctx := agentCtx(context.Background(), w.ws, seam.PermissionTierFull)
			direct, err := w.tool.Run(ctx, params)
			if err != nil || direct.ExitCode != 0 || strings.TrimSpace(direct.Stdout) != tt.want {
				t.Errorf("direct exit=%d, child stdout=%q, stderr=%q, err=%v; want %q", direct.ExitCode, direct.Stdout, direct.Stderr, err, tt.want)
			}
		})
	}
}
