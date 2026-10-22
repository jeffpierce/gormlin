package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestConfigFileWatchOccurrenceReplayAndReturn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	path := filepath.Join(root, "gormlin.json")
	db := freshStartupLedger(t, root)
	authority := freshStartupConfig(t, db, root, true)
	write := func(value string) error {
		body := []byte(`{"browser_homepage":"` + value + `"}`)
		return os.WriteFile(path, body, 0o600)
	}
	if err := write("https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	var callsMu sync.Mutex
	var calls []seam.OpaqueID
	lostAck := true
	if err := authority.SetControlDelegate(func(ctx context.Context, command seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error) {
		callsMu.Lock()
		calls = append(calls, command.CommandID)
		callsMu.Unlock()
		prepared, _, err := authority.PrepareCurrentControlChange(ctx, command)
		if err != nil {
			return seam.ConfigApplyReceipt{}, err
		}
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			return seam.ConfigApplyReceipt{}, err
		}
		receipt, err := authority.ApplyPreparedControlTx(ctx, tx, prepared)
		if err != nil {
			_ = tx.Rollback()
			return receipt, err
		}
		if prepared.Replayed() {
			_ = tx.Rollback()
		} else if err = tx.Commit(); err != nil {
			return receipt, err
		}
		if lostAck {
			lostAck = false
			if err := write("https://example.com/b"); err != nil {
				return receipt, err
			}
			return receipt, errors.New("controlled lost acknowledgement after durable commit")
		}
		if _, err = authority.ObserveControlCommit(ctx, receipt); err != nil {
			return receipt, err
		}
		return receipt, nil
	}); err != nil {
		t.Fatal(err)
	}
	stop := startConfigFileWatch(ctx, authority, path, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer stop()
	waitForBootstrapFile(t, db, authority, root, "https://example.com/b", 2)
	if err := write("https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	waitForBootstrapFile(t, db, authority, root, "https://example.com/a", 3)

	callsMu.Lock()
	calls = append([]seam.OpaqueID(nil), calls...)
	callsMu.Unlock()
	if len(calls) != 4 || calls[0] != calls[1] || calls[1] == calls[2] || calls[2] == calls[3] {
		t.Fatalf("watcher command occurrence order: %q", calls)
	}
	if calls[0] == calls[3] {
		t.Fatal("A→B→A reused the first A command ID")
	}
	read, err := db.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := read.Query(ctx, "SELECT command_id FROM configuration_actions WHERE source='file' ORDER BY rowid")
	if err != nil {
		_ = read.Close()
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	_ = read.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 3 || ids[0] != string(calls[0]) || ids[1] != string(calls[2]) || ids[2] != string(calls[3]) {
		t.Fatalf("durable file action IDs: %q; calls %q", ids, calls)
	}
	if got := authority.Current().Config.BrowserHomepage; got != "https://example.com/a" {
		t.Fatalf("last A occurrence was not applied: %q", got)
	}
	t.Logf("lost-ack calls reused %q; durable A→B→A action IDs are %q", calls[0], ids)
}

func waitForBootstrapFile(t *testing.T, db *ledger.Ledger, authority *config.Authority, root, homepage string, actions int) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		current, err := authority.Read(context.Background())
		if err == nil && current.Config.BrowserHomepage == homepage {
			input, _, readErr := config.ReadBootstrapFile(root)
			if readErr == nil && current.Config.BootstrapFileDigest == input.Digest {
				read, readErr := db.BeginRead(context.Background())
				if readErr == nil {
					var count int
					readErr = read.QueryRow(context.Background(), "SELECT COUNT(*) FROM configuration_actions WHERE source='file'").Scan(&count)
					_ = read.Close()
					if readErr == nil && count == actions {
						return
					}
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("watcher did not apply bootstrap value %q", homepage)
}
