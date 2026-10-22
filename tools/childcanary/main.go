// Command childcanary is a developer-only witness for durable child admission.
// It intentionally stops at the conversation/config boundary: no provider,
// browser, GUI, runtime, credential, or user profile is involved.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

const (
	markerName    = "childcanary.json"
	stateName     = "childcanary.state.json"
	wakeStateName = "childcanary.wake.state.json"
	markerKind    = "gormlin-childcanary"
	stateSchema   = "gormlin.child.canary.state.v1"
)

type marker struct {
	Kind   string `json:"kind"`
	Schema string `json:"schema"`
}

type receipt struct {
	Schema         string            `json:"schema"`
	Phase          string            `json:"phase"`
	PID            int               `json:"pid"`
	Root           string            `json:"root"`
	LedgerIdentity string            `json:"ledger_identity"`
	Parent         string            `json:"parent_conversation_id,omitempty"`
	Admissions     []string          `json:"admission_receipt_ids,omitempty"`
	Outcomes       map[string]string `json:"outcomes,omitempty"`
	Error          string            `json:"error,omitempty"`
}

func main() {
	root, phase, err := parseFlags()
	if err != nil {
		fmt.Fprintln(os.Stderr, "childcanary:", err)
		os.Exit(2)
	}
	ctx := context.Background()
	r := receipt{Schema: "gormlin.child.canary.receipt.v1", Phase: phase, PID: os.Getpid(), Root: root, Outcomes: map[string]string{}}
	var runErr error
	switch phase {
	case "create":
		r, runErr = create(ctx, root, r)
	case "reopen":
		r, runErr = reopen(ctx, root, r)
	case "wake-create":
		r, runErr = wakeCreate(ctx, root, r)
	case "wake-reopen":
		r, runErr = wakeReopen(ctx, root, r)
	}
	if runErr != nil {
		r.Error = runErr.Error()
	}
	if err := writeReceipt(r); err != nil {
		fmt.Fprintln(os.Stderr, "childcanary receipt:", err)
		os.Exit(1)
	}
	if runErr != nil {
		fmt.Fprintln(os.Stderr, "childcanary:", runErr)
		os.Exit(1)
	}
}

func parseFlags() (string, string, error) {
	var root, phase string
	flag.StringVar(&root, "root", "", "required isolated canary data root")
	flag.StringVar(&phase, "phase", "", "required phase: create or reopen")
	flag.Parse()
	if flag.NArg() != 0 {
		return "", "", errors.New("positional arguments are not accepted")
	}
	if root == "" {
		return "", "", errors.New("--root is required")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", "", fmt.Errorf("resolve --root: %w", err)
	}
	root = filepath.Clean(absolute)
	if phase != "create" && phase != "reopen" && phase != "wake-create" && phase != "wake-reopen" {
		return "", "", errors.New("--phase must be create, reopen, wake-create, or wake-reopen")
	}
	return root, phase, nil
}

func writeReceipt(r receipt) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(raw) > 64*1024 {
		return errors.New("receipt exceeds 64 KiB")
	}
	// The stdout object is deliberately bounded and contains identities/outcomes
	// only; command content and configuration details stay in the ledger.
	if _, err = os.Stdout.Write(append(raw, '\n')); err != nil {
		return err
	}
	return nil
}

func logForCanary() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}
