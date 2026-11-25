package ownership

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// settingsSection is the settings.json section this package owns: the
// persistent "agents may acquire the browser" switch. Leases, owners, the
// Allow agent grant order and transition receipts live only in the running
// Authority; receipts are log lines. A section written by an older build may
// still carry eligibleAfter (a wall-clock grant time); it is no longer read and
// the next switch write drops it.
const settingsSection = "browserOwnership"

type persistedSettings struct {
	AutoAcquire bool `json:"autoAcquire"`
}

type Store struct{ homes *homes.Homes }

func NewStore(l *homes.Homes) *Store { return &Store{homes: l} }

// Settings returns the stored switch; an absent section means auto-acquire on.
func (s *Store) Settings(_ context.Context) (bool, error) {
	if s == nil || s.homes == nil {
		return false, fmt.Errorf("browser ownership: store unavailable")
	}
	cur := persistedSettings{AutoAcquire: true}
	if _, err := s.homes.Settings.Read(settingsSection, &cur); err != nil {
		return false, fmt.Errorf("browser ownership: read settings: %w", err)
	}
	return cur.AutoAcquire, nil
}

// WriteSwitch stores the auto-acquire switch.
func (s *Store) WriteSwitch(auto bool, cause string) error {
	if s == nil || s.homes == nil {
		return fmt.Errorf("browser ownership: store unavailable")
	}
	cur := persistedSettings{AutoAcquire: auto}
	if err := s.homes.Settings.Write(settingsSection, cur); err != nil {
		return fmt.Errorf("browser ownership: write settings: %w", err)
	}
	slog.Default().Info("browser ownership switch written", "module", "browser", "auto_acquire", auto, "cause", cause)
	return nil
}
