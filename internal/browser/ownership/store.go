package ownership

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// settingsSection is the settings.json section this package owns: the
// persistent "agents may acquire the browser" switch. Leases, owners and
// transition receipts live only in the running Authority; receipts are log lines.
const settingsSection = "browserOwnership"

type persistedSettings struct {
	AutoAcquire   bool   `json:"autoAcquire"`
	EligibleAfter string `json:"eligibleAfter,omitempty"`
}

type Store struct{ homes *homes.Homes }

func NewStore(l *homes.Homes) *Store { return &Store{homes: l} }

// Settings returns the stored switch; an absent section means auto-acquire on.
func (s *Store) Settings(_ context.Context) (bool, time.Time, error) {
	if s == nil || s.homes == nil {
		return false, time.Time{}, fmt.Errorf("browser ownership: store unavailable")
	}
	cur := persistedSettings{AutoAcquire: true}
	found, err := s.homes.Settings.Read(settingsSection, &cur)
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

// WriteSwitch stores the auto-acquire switch and its eligibility time.
func (s *Store) WriteSwitch(auto bool, after time.Time, cause string) error {
	if s == nil || s.homes == nil {
		return fmt.Errorf("browser ownership: store unavailable")
	}
	cur := persistedSettings{AutoAcquire: auto}
	if !after.IsZero() {
		cur.EligibleAfter = after.Format(time.RFC3339Nano)
	}
	if err := s.homes.Settings.Write(settingsSection, cur); err != nil {
		return fmt.Errorf("browser ownership: write settings: %w", err)
	}
	slog.Default().Info("browser ownership switch written", "module", "browser", "auto_acquire", auto, "cause", cause)
	return nil
}
