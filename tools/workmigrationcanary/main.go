// Command workmigrationcanary witnesses the conversation schema transition
// from migration 20 through common frame ownership migration 22.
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
	"reflect"

	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	_ "github.com/jeffpierce/gormlin/internal/credentialauthority"
	_ "github.com/jeffpierce/gormlin/internal/joboutput"
	_ "github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	_ "github.com/jeffpierce/gormlin/internal/providergeneration"
	_ "github.com/jeffpierce/gormlin/internal/usage"
)

func init() {
	ledger.Register(config.ProviderCommandMigration())
	ledger.Register(conversation.ChildAdmissionMigration())
}

type receipt struct {
	Schema               string `json:"schema"`
	PID                  int    `json:"pid"`
	Root                 string `json:"root"`
	LedgerIdentity       string `json:"ledger_identity,omitempty"`
	From                 int    `json:"from"`
	To                   int    `json:"to"`
	PreFrom              int    `json:"pre_from"`
	PreTo                int    `json:"pre_to"`
	OriginRows           int    `json:"origin_rows"`
	FrameRows            int    `json:"frame_rows"`
	DeliveryRows         int    `json:"delivery_rows"`
	BeforeHash           string `json:"before_hash,omitempty"`
	AfterHash            string `json:"after_hash,omitempty"`
	ForeignKeyViolations int    `json:"foreign_key_violations"`
	DispatchTrigger      bool   `json:"dispatch_trigger"`
	WorkTrigger          bool   `json:"work_trigger"`
	Error                string `json:"error,omitempty"`
}

func main() {
	root, err := parseRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "workmigrationcanary:", err)
		os.Exit(2)
	}
	r := receipt{Schema: "gormlin.work-migration.canary.v1", PID: os.Getpid(), Root: root}
	if err = run(context.Background(), root, &r); err != nil {
		r.Error = err.Error()
	}
	if printErr := printReceipt(r); printErr != nil {
		fmt.Fprintln(os.Stderr, "workmigrationcanary receipt:", printErr)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "workmigrationcanary:", err)
		os.Exit(1)
	}
}

func parseRoot() (string, error) {
	var raw string
	flag.StringVar(&raw, "root", "", "required new isolated witness root")
	flag.Parse()
	if flag.NArg() != 0 {
		return "", errors.New("positional arguments are not accepted")
	}
	if raw == "" {
		return "", errors.New("--root is required")
	}
	root, err := filepath.Abs(filepath.Clean(raw))
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	return root, nil
}

func run(ctx context.Context, root string, r *receipt) error {
	if _, err := os.Stat(root); err == nil {
		return fmt.Errorf("root already exists and is refused: %s", root)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect root: %w", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("create root: %w", err)
	}
	l, err := ledger.Open(ctx, filepath.Join(root, "ledger.db"), witnessLogger())
	if err != nil {
		return err
	}
	defer l.Close()
	r.LedgerIdentity = l.Identity()
	r.PreFrom, r.PreTo, err = l.Migrate(ctx)
	if err != nil {
		return fmt.Errorf("migrate through child schema: %w", err)
	}
	if r.PreTo != conversation.ChildAdmissionMigrationVersion {
		return fmt.Errorf("pre-migration ended at %d, want %d", r.PreTo, conversation.ChildAdmissionMigrationVersion)
	}
	if err := seedFixture(ctx, l); err != nil {
		return err
	}
	before, err := snapshotLedger(ctx, l)
	if err != nil {
		return fmt.Errorf("snapshot pre21 fixture: %w", err)
	}
	ledger.Register(conversation.WakeAdmissionMigration())
	ledger.Register(conversation.WorkFrameMigration())
	r.From, r.To, err = l.Migrate(ctx)
	if err != nil {
		return fmt.Errorf("migrate wake and common frames: %w", err)
	}
	if r.From != conversation.ChildAdmissionMigrationVersion || r.To != conversation.WorkFrameMigrationVersion {
		return fmt.Errorf("migration receipt %d to %d does not cover 20 to 22", r.From, r.To)
	}
	after, err := snapshotLedger(ctx, l)
	if err != nil {
		return fmt.Errorf("snapshot post22 fixture: %w", err)
	}
	r.OriginRows, r.FrameRows, r.DeliveryRows = len(before.Origins), len(before.Frames), len(before.Deliveries)
	r.BeforeHash, r.AfterHash = snapshotHash(before), snapshotHash(after)
	if !reflect.DeepEqual(before, after) {
		return errors.New("migration changed a preserved origin, frame, or delivery field")
	}
	r.ForeignKeyViolations, err = foreignKeyViolations(ctx, l)
	if err != nil {
		return err
	}
	if r.ForeignKeyViolations != 0 {
		return fmt.Errorf("foreign_key_check found %d violations", r.ForeignKeyViolations)
	}
	r.DispatchTrigger, r.WorkTrigger, err = verifySourceTriggers(ctx, l)
	if err != nil {
		return err
	}
	return l.Close()
}

func witnessLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

func printReceipt(r receipt) error {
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
