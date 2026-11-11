package computeruse

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// What the helper wrote before it failed always reaches the caller, whatever
// debug modules are selected: on 2026-11-10 a failed screenshot said only
// "exited with code 2" because this output was withheld unless debug was on.
func TestWorkerFailureAlwaysCarriesTheHelpersOutput(t *testing.T) {
	handler := diag.New()
	log := slog.New(handler)
	ctx := context.Background()
	backend := &workerBackend{dataRoot: t.TempDir(), log: log}
	directory := filepath.Join(backend.dataRoot, "computer-use", "diagnostics")
	for _, modules := range [][]string{{"bridge"}, {"computer"}, nil} {
		handler.SetModules(modules)
		message := backend.debugDiagnostic(ctx, []byte("native stack  line two"))
		if !strings.Contains(message, "native stack line two") || !strings.Contains(message, directory) {
			t.Fatalf("with modules %v the failure message lacks the helper output or its file: %q", modules, message)
		}
	}
	if message := backend.debugDiagnostic(ctx, nil); message != "" {
		t.Fatalf("no helper output gave a message: %q", message)
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 3 {
		t.Fatalf("diagnostic files: %v, %v", entries, err)
	}
}

// A crashed helper writes its cause first and thousands of bytes of idle
// goroutines after it. On 2026-11-11 the message kept the last 1,500 bytes, so
// an uncaught NSRangeException reached the agent as garbage-collector frames.
func TestWorkerFailureMessageKeepsTheStartOfACrashDump(t *testing.T) {
	cause := "*** Terminating app due to uncaught exception 'NSRangeException'"
	dump := cause + "\n" + strings.Repeat("goroutine 37 [GC worker (idle)]:\n", 400)
	backend := &workerBackend{dataRoot: t.TempDir(), log: slog.New(diag.New())}
	if message := backend.debugDiagnostic(context.Background(), []byte(dump)); !strings.Contains(message, cause) {
		t.Fatalf("the failure message lacks the cause at the start of the dump: %.200q", message)
	}
}
