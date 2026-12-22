//go:build windows

package exec

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestProjectWindowsRefusals(t *testing.T) {
	w := newProjectWorld(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	refused := func(root string, p Params, want string) {
		t.Helper()
		ctx := w.ctx(t)
		execution := tools.ExecutionContextFrom(ctx)
		execution.WorkspaceRoot = root
		_, err := w.tool.Prepare(tools.WithExecutionContext(ctx, execution), p)
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != seam.CodeProjectReadBoundaryUnavailable || typed.Fallback != seam.FallbackNever || !strings.Contains(err.Error(), want) {
			t.Errorf("root %q %+v: %v, want a refusal with %q", root, p, err, want)
		}
		t.Log(err)
	}
	cmd := Params{Command: "cmd.exe", Args: []string{"/c", "exit"}}
	refused(filepath.VolumeName(home)+`\`, cmd, "contains your home folder")
	refused(filepath.Dir(home), cmd, "contains your home folder")
	refused(w.project, Params{Command: "wsl.exe", Args: []string{"true"}}, "WSL")
	refused(w.project, Params{Command: `C:\Program Files\WindowsApps\Some.App_1\pwsh.exe`, Args: []string{"-v"}}, "Microsoft Store")
	w.rules[0].Scope = "path:" + filepath.Dir(home)
	refused(w.project, cmd, "contains your user profile")
	w.rules = nil
	w.tool.confiner.GuardedKeys = nil
	refused(w.project, cmd, "no user environment keys")
	w.tool.confiner.ReadProjectBoundary = nil
	refused(w.project, cmd, "could not supply")

	if got := secretNames([]string{"Path", "CUDA_PATH", "TOKENIZERS_PARALLELISM", "openai_api_key", "MY_TOKEN", "DB_PASSWORD"}); !slices.Equal(got, []string{"DB_PASSWORD", "MY_TOKEN", "openai_api_key"}) {
		t.Errorf("secret names: %v", got)
	}
}

// No file permission changes and nothing stays behind, after a normal end and
// after the host's job is killed.
func TestProjectWindowsLeavesNothingBehind(t *testing.T) {
	w := newProjectWorld(t)
	paths := []string{w.base, w.project, filepath.Join(w.project, "file.txt"), w.sibling, w.vault, filepath.Join(w.vault, "file.txt"), w.added}
	before := permissions(t, paths)
	boxes := sandboxFolders(t)
	w.expect(t, map[string]bool{"read=file.txt": true, "read=" + filepath.Join(w.vault, "file.txt"): false})
	if after := permissions(t, paths); !slices.Equal(after, before) {
		t.Errorf("permissions after a normal end: %v, were %v", after, before)
	}

	process, out, release := w.start(t, Params{Command: filepath.Join(w.project, "child.exe"), Args: []string{"-test.run=^TestProjectSandboxChild$", "--", "sleep="}})
	for deadline := time.Now().Add(30 * time.Second); !strings.Contains(out.String(), "SLEEPING"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("child did not start: %q", out)
		}
	}
	killed := time.Now()
	if err := process.Terminate(w.ctx(t)); err != nil {
		t.Fatal(err)
	}
	if exit, err := process.Wait(w.ctx(t)); err != nil || time.Since(killed) > 20*time.Second || len(exit.EscapedSeen) != 0 {
		t.Fatalf("a stopped child kept running for %s: %+v %v", time.Since(killed), exit, err)
	}
	release()
	if after := permissions(t, paths); !slices.Equal(after, before) {
		t.Errorf("permissions after a killed child: %v, were %v", after, before)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		left := slices.DeleteFunc(sandboxFolders(t), func(name string) bool { return slices.Contains(boxes, name) })
		if len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment folders left behind: %v", left)
		}
	}
}

func permissions(t *testing.T, paths []string) (out []string) {
	t.Helper()
	for _, path := range paths {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.Base(path)+" "+sd.String())
	}
	return out
}

func sandboxFolders(t *testing.T) (out []string) {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages", "sandbox.*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}
