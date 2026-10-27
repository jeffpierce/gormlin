package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// HasDurableHistory reports structural existence only: whether settings.json
// holds any credential source, reference or stored API-key row. Disabled
// records count. No key, locator, subject value or credential material is
// returned.
func HasDurableHistory(_ context.Context, db *ledger.Ledger) (bool, error) {
	settings := db.Homes().Settings
	var w credentialsWire
	if _, err := settings.Read(credentialsSection, &w); err != nil {
		return false, err
	}
	if len(w.Sources) > 0 || len(w.References) > 0 {
		return true, nil
	}
	var m materialDoc
	if _, err := settings.Read(materialSection, &m); err != nil {
		return false, err
	}
	return len(m.Rows) > 0, nil
}
