//go:build windows

package jobprocess

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// This fixture only runs its own test executable. Every child is hidden,
// self-bounded, and remains in the exact job inherited from its fixture root.
func TestJobListHelperProcess(t *testing.T) {
	mode := os.Getenv("GORMLIN_JOB_LIST_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "leaf":
		fmt.Fprintln(os.Stdout, "owned-leaf-ready")
		time.Sleep(10 * time.Second)
		os.Exit(0)
	case "root":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(91)
		}
		child := exec.Command(exe, "-test.run=^TestJobListHelperProcess$")
		child.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "GORMLIN_JOB_LIST_HELPER=leaf"}
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		if err := child.Start(); err != nil {
			os.Exit(92)
		}
		fmt.Fprintln(os.Stdout, "owned-root-exiting")
		child.Process.Release()
		os.Exit(0)
	case "exit":
		fmt.Fprintln(os.Stdout, "owned-stdout")
		fmt.Fprintln(os.Stderr, "owned-stderr")
		os.Exit(23)
	case "marker":
		// Leaves a file behind only if this process ever runs an instruction.
		if err := os.WriteFile(os.Getenv("GORMLIN_JOB_LIST_MARKER"), []byte("ran"), 0o644); err != nil {
			os.Exit(94)
		}
		os.Exit(0)
	default:
		os.Exit(93)
	}
}

func jobListHelperSpec(t *testing.T, mode string) seam.JobProcessSpec {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return seam.JobProcessSpec{Executable: exe, Args: []string{"-test.run=^TestJobListHelperProcess$"},
		Env: []string{"SystemRoot=" + os.Getenv("SystemRoot"), "GORMLIN_JOB_LIST_HELPER=" + mode}}
}
