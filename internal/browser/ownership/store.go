package ownership

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// settingsSection is the settings.json section this package owns: the
// persistent "agents may acquire the browser" switch. Leases, owners and
// transition receipts live only in the running Authority; receipts are log lines.
const settingsSection = "browserOwnership"

type persistedSettings struct {
	AutoAcquire   bool   `json:"autoAcquire"`
	EligibleAfter string `json:"eligibleAfter,omitempty"`
}

type Store struct{ ledger *ledger.Ledger }

func NewStore(l *ledger.Ledger) *Store { return &Store{ledger: l} }

// Settings returns the stored switch; an absent section means auto-acquire on.
func (s *Store) Settings(_ context.Context) (bool, time.Time, error) {
	if s == nil || s.ledger == nil {
		return false, time.Time{}, fmt.Errorf("browser ownership: store unavailable")
	}
	cur := persistedSettings{AutoAcquire: true}
	found, err := s.ledger.Homes().Settings.Read(settingsSection, &cur)
	if err != nil {
		return false, time.Time{}, fmt.Errorf("browser ownership: read settings: %w", err)
	}
	var at time.Time
	if found && cur.EligibleAfter != "" {
		if at, err = time.Parse(time.RFC3339Nano, cur.EligibleAfter); err != nil {
			return false, time.Time{}, fmt.Errorf("browser ownership: settings eligibleAfter: %w", err)
		}
	}
	return cur.AutoAcquire, at, nil
}

// Record validates the transition receipt and writes the switch when it
// changed (updateSettings). The receipt itself is logged by the caller, not stored.
func (s *Store) Record(_ context.Context, r seam.BrowserOwnershipReceipt, auto bool, after time.Time, updateSettings bool) error {
	if r.ReceiptID == "" || r.OperationID == "" || r.TargetID == "" || r.Generation == 0 || r.CreatedAt.IsZero() {
		return fmt.Errorf("browser ownership: invalid receipt")
	}
	if s == nil || s.ledger == nil {
		return fmt.Errorf("browser ownership: store unavailable")
	}
	if !updateSettings {
		return nil
	}
	cur := persistedSettings{AutoAcquire: auto}
	if !after.IsZero() {
		cur.EligibleAfter = after.Format(time.RFC3339Nano)
	}
	if err := s.ledger.Homes().Settings.Write(settingsSection, cur); err != nil {
		return fmt.Errorf("browser ownership: write settings: %w", err)
	}
	slog.Default().Info("browser ownership switch written", "module", "browser", "operation_id", r.OperationID,
		"target_id", r.TargetID, "generation", r.Generation, "auto_acquire", auto, "cause", r.Cause)
	return nil
}

// SettingsForStartup reads the switch for a new Authority. Without receipt
// history there is no legacy idle-expiry repair: recovered is always false and
// latchCause is empty.
func (s *Store) SettingsForStartup(ctx context.Context, target string, generation uint64, operator seam.SurfaceEndpoint) (bool, time.Time, bool, string, error) {
	if s == nil || target == "" || generation == 0 {
		return false, time.Time{}, false, "invalid_startup_target_or_generation", fmt.Errorf("browser ownership: invalid startup target or generation")
	}
	if _, err := newRegistry(operator); err != nil {
		return false, time.Time{}, false, "invalid_startup_operator", err
	}
	auto, after, err := s.Settings(ctx)
	return auto, after, false, "", err
}
