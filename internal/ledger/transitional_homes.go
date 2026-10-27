package ledger

import "github.com/jeffpierce/gormlin/internal/homes"

// Homes returns the data root's plain-file homes. The ledger carries them
// only while packages move off it (wave B); wave C replaces every
// *ledger.Ledger with *homes.Homes and deletes this package. A ledger whose
// homes were never set fails here, at the cause.
func (l *Ledger) Homes() *homes.Homes {
	if l.homes == nil {
		panic("ledger: UseHomes was not called before Homes; call l.UseHomes(homes.Open(dataRoot, log)) after ledger.Open")
	}
	return l.homes
}

// UseHomes attaches the data root's homes (cmd/gormlin boot, and tests).
func (l *Ledger) UseHomes(h *homes.Homes) { l.homes = h }
