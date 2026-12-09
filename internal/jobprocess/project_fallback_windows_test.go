//go:build windows

package jobprocess

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestProjectLPACStartFallbackIsConfinedAndNoisy(t *testing.T) {
	receipt := &seam.WindowsLPACLaunch{PackageSID: "S-1-15-2-123", ReadRoots: []string{"C:\\tools"},
		WriteRoots: []string{"C:\\project", "C:\\temp"}, DeniedClasses: []string{"credentials"},
		Agent: "agent-a", OperationID: "operation-a", ToolCallID: "call-a"}
	spec := seam.JobProcessSpec{Executable: `C:\portable\pwsh.exe`, Confinement: seam.ConfineLPAC, WindowsLPAC: receipt}
	lpacCause := errors.New("LPAC create_process: access denied")
	var logs, output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	launches := 0
	proc, err := retryRegularAppContainer(spec, func(source seam.JobOutputSource, b []byte) {
		if source == seam.JobStdout {
			output.Write(b)
		}
	}, lpacCause, log, func(fallback seam.JobProcessSpec) (seam.JobProcess, error) {
		launches++
		if fallback.Confinement != seam.ConfineAppContainer {
			t.Fatalf("fallback confinement=%q", fallback.Confinement)
		}
		if fallback.WindowsLPAC != receipt || fallback.WindowsLPAC.PackageSID != receipt.PackageSID ||
			strings.Join(fallback.WindowsLPAC.ReadRoots, ",") != "C:\\tools" ||
			strings.Join(fallback.WindowsLPAC.WriteRoots, ",") != "C:\\project,C:\\temp" ||
			strings.Join(fallback.WindowsLPAC.DeniedClasses, ",") != "credentials" {
			t.Fatalf("fallback changed the existing grants: %+v", fallback.WindowsLPAC)
		}
		return nil, nil // fake launcher: no OS process or AppContainer is started.
	})
	if err != nil || proc != nil || launches != 1 {
		t.Fatalf("fallback result proc=%v launches=%d err=%v", proc, launches, err)
	}
	if !strings.Contains(output.String(), "Ran in a regular AppContainer: LPAC could not start pwsh (") {
		t.Fatalf("missing visible result line: %q", output.String())
	}
	for _, field := range []string{`"msg":"project exec fell back to a regular AppContainer"`,
		`"module":"tools.exec"`, `"operation_id":"operation-a"`, `"tool_call_id":"call-a"`,
		`"agent":"agent-a"`, `"cause":"LPAC create_process: access denied"`, `"receipt":true`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("warning missing %s: %s", field, logs.String())
		}
	}

	nonStart := failure("attribute_list", errors.New("LPAC attributes unavailable"))
	called := false
	if shouldFallbackLPAC(spec, nonStart) {
		called = true
	}
	if called || shouldFallbackLPAC(spec, seam.WindowsProjectReadUnavailable("wrong package SID")) {
		t.Fatal("non-start LPAC failures must remain typed refusals without fallback")
	}

	_, err = retryRegularAppContainer(spec, nil, lpacCause, log, func(seam.JobProcessSpec) (seam.JobProcess, error) {
		return nil, errors.New("regular CreateProcess denied")
	})
	var refusal seam.TypedError
	if !errors.As(err, &refusal) || refusal.Code != seam.CodeProjectReadBoundaryUnavailable ||
		!strings.Contains(refusal.UnderlyingCause.Message, "LPAC start failed:") ||
		!strings.Contains(refusal.UnderlyingCause.Message, "regular AppContainer start failed:") {
		t.Fatalf("second launch failure was not a typed refusal naming both failures: %v", err)
	}
}

func TestProjectLPACFallbackTriggerStatuses(t *testing.T) {
	for _, tc := range []struct {
		status uint32
		want   bool
	}{{0xC0000142, true}, {0xC0000135, true}, {0xC0000022, true}, {0, false}, {0xC0000005, false}} {
		if got := loaderFailureStatus(tc.status); got != tc.want {
			t.Errorf("loaderFailureStatus(%#x)=%v, want %v", tc.status, got, tc.want)
		}
	}
	spec := seam.JobProcessSpec{Executable: `C:\portable\pwsh.exe`, Confinement: seam.ConfineLPAC}
	if shouldFallbackLPAC(spec, failure("resume_thread", errors.New("resume failed"))) {
		t.Fatal("resume failure is not a start failure and must not fall back")
	}
	if !shouldFallbackLPAC(spec, failure("create_process", errors.New("refused"))) {
		t.Fatal("CreateProcess refusal must trigger fallback")
	}
}
