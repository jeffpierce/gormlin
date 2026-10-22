package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

// This explicit helper mode runs before CEF, config, profiles and the ledger.
// It is the same packaged executable, contained by the host's process owner.
func computerUseWorkerMain(args []string, stdout, stderr io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != "--computer-use-worker" {
		return false, 0
	}
	if len(args) != 2 {
		fmt.Fprintln(stderr, "computer-use worker requires one request file")
		return true, exitUsage
	}
	if err := computeruse.RunWorker(args[1], stdout); err != nil {
		fmt.Fprintln(stderr, "computer-use worker failed:", err)
		return true, exitFailure
	}
	return true, exitOK
}

func newComputerUse(db *ledger.Ledger, dataRoot string, log *slog.Logger) (*computeruse.Service, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	backend := computeruse.NewWorkerBackend(exe, dataRoot, log)
	service, err := computeruse.New(db, backend, computeruse.NewIndicator(), log)
	if err != nil {
		_ = backend.Close()
	}
	return service, err
}
