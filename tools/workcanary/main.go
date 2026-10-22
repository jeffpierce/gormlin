// Command workcanary is a bounded developer witness for trusted native work.
// It composes the production authorities; it does not provide a fake provider.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

const (
	markerName  = "workcanary.json"
	stateName   = "workcanary.state.json"
	markerKind  = "gormlin-workcanary"
	stateSchema = "gormlin.work.canary.state.v1"
)

type marker struct {
	Kind   string `json:"kind"`
	Schema string `json:"schema"`
}

type receipt struct {
	DecisionWitness      bool                     `json:"decision_witness,omitempty"`
	ChildResults         bool                     `json:"child_results,omitempty"`
	ChildResultWitness   *childPublicationReceipt `json:"child_result_witness,omitempty"`
	RecoveryWitness      *recoveryReceipt         `json:"recovery_witness,omitempty"`
	AdmissionDecision    *decisionReceipt         `json:"admission_decision,omitempty"`
	Dispatches           []savedDispatch          `json:"dispatches,omitempty"`
	Rollback             bool                     `json:"rollback_control,omitempty"`
	CountsBefore         *durableCounts           `json:"counts_before,omitempty"`
	CountsAfter          *durableCounts           `json:"counts_after,omitempty"`
	Schema               string                   `json:"schema"`
	Phase                string                   `json:"phase"`
	Serial               bool                     `json:"serial,omitempty"`
	PID                  int                      `json:"pid"`
	Root                 string                   `json:"root"`
	LedgerIdentity       string                   `json:"ledger_identity,omitempty"`
	Origin               string                   `json:"work_origin_id,omitempty"`
	Invocation           string                   `json:"invocation_id,omitempty"`
	Operation            string                   `json:"operation_id,omitempty"`
	Receipt              string                   `json:"receipt_id,omitempty"`
	Binding              string                   `json:"binding_id,omitempty"`
	RouteGeneration      int                      `json:"route_generation,omitempty"`
	CredentialGeneration int64                    `json:"credential_generation,omitempty"`
	Outcome              string                   `json:"outcome,omitempty"`
	Cancellation         string                   `json:"cancellation,omitempty"`
	CancelQueued         bool                     `json:"cancel_queued,omitempty"`
	Replayed             bool                     `json:"replayed,omitempty"`
	Error                string                   `json:"error,omitempty"`
}

type flags struct {
	root, phase, executable, codexHome                                 string
	serial, cancelQueued, decisionWitness, childResults, childRecovery bool
}

func main() {
	f, err := parseFlags()
	if err != nil {
		fmt.Fprintln(os.Stderr, "workcanary:", err)
		os.Exit(2)
	}
	if f.childResults || f.childRecovery {
		f.serial = true
	}
	r := receipt{Schema: "gormlin.work.canary.receipt.v1", Phase: f.phase, PID: os.Getpid(), Root: f.root, Serial: f.serial, CancelQueued: f.cancelQueued, DecisionWitness: f.decisionWitness, ChildResults: f.childResults}
	ctx := context.Background()
	if f.phase == "create" {
		if f.decisionWitness {
			r, err = createDecision(ctx, f, r)
		} else if f.childResults {
			r, err = createChildResults(ctx, f, r)
		} else if f.childRecovery {
			r, err = createChildRecovery(ctx, f, r)
		} else {
			r, err = create(ctx, f, r)
		}
	} else if f.decisionWitness {
		r, err = reopenDecision(ctx, f.root, r)
	} else if f.childResults {
		r, err = reopenChildResults(ctx, f.root, r)
	} else if f.childRecovery {
		r, err = reopenChildRecovery(ctx, f.root, r)
	} else {
		r, err = reopen(ctx, f.root, r)
	}
	if err != nil {
		r.Error = err.Error()
	}
	if e := emitReceipt(r); e != nil {
		fmt.Fprintln(os.Stderr, "workcanary receipt:", e)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "workcanary:", err)
		os.Exit(1)
	}
}

func parseFlags() (flags, error) {
	var f flags
	flag.StringVar(&f.root, "root", "", "absolute isolated data root")
	flag.StringVar(&f.phase, "phase", "", "create or reopen")
	flag.StringVar(&f.executable, "codex-executable", "", "absolute Codex executable (create)")
	flag.StringVar(&f.codexHome, "codex-home", "", "absolute source Codex home (create)")
	flag.BoolVar(&f.serial, "serial", false, "run child native turns sequentially; does not prove sibling concurrency")
	flag.BoolVar(&f.cancelQueued, "cancel-queued", false, "cancel the second child after its production home-wait queued receipt")
	flag.BoolVar(&f.decisionWitness, "decision-witness", false, "run the durable pre-admission decision witness")
	flag.BoolVar(&f.childResults, "child-results", false, "run the durable child-result capture and publication witness")
	flag.BoolVar(&f.childRecovery, "child-recovery", false, "run the native retained-attempt recovery and child-result witness")
	flag.Parse()
	if flag.NArg() != 0 {
		return f, errors.New("positional arguments are not accepted")
	}
	if f.decisionWitness && (f.serial || f.cancelQueued || f.childResults || f.childRecovery) {
		return f, errors.New("--decision-witness cannot be combined with --serial, --cancel-queued, --child-results, or --child-recovery")
	}
	if (f.childResults || f.childRecovery) && f.cancelQueued {
		return f, errors.New("--child-results and --child-recovery cannot be combined with --cancel-queued")
	}
	if f.childResults && f.childRecovery {
		return f, errors.New("--child-results and --child-recovery are mutually exclusive")
	}
	if f.serial && f.cancelQueued {
		return f, errors.New("--cancel-queued is mutually exclusive with --serial")
	}
	if f.root == "" {
		return f, errors.New("--root is required")
	}
	root, err := filepath.Abs(f.root)
	if err != nil {
		return f, fmt.Errorf("resolve --root: %w", err)
	}
	f.root = filepath.Clean(root)
	if f.phase != "create" && f.phase != "reopen" {
		return f, errors.New("--phase must be create or reopen")
	}
	if f.phase == "create" {
		if !filepath.IsAbs(f.executable) || !filepath.IsAbs(f.codexHome) {
			return f, errors.New("create requires literal absolute --codex-executable and --codex-home")
		}
	}
	return f, nil
}

func emitReceipt(r receipt) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(raw) > 64*1024 {
		return errors.New("receipt exceeds 64 KiB")
	}
	_, err = os.Stdout.Write(append(raw, '\n'))
	return err
}

func writeJSON(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(raw) > 2*1024*1024 {
		return fmt.Errorf("%s exceeds 2 MiB", filepath.Base(path))
	}
	return os.WriteFile(path, raw, 0o600)
}

func readJSON(path string, v any) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > 2*1024*1024 {
		return errors.New("saved state exceeds 2 MiB")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}
