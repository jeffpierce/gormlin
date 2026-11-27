package dag

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordName is a record's unit_kind when it is a unit event and its message
// otherwise, so probes can wait for either.
func recordName(r slog.Record) string {
	if r.Message != diag.UnitEventMessage {
		return r.Message
	}
	return unitAttr(r, seam.KeyUnitKind)
}

// unitAttr returns a top-level attribute, or a unit field (fields.<key>), as
// text.
func unitAttr(r slog.Record, key string) string {
	out := ""
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			out = a.Value.Resolve().String()
			return false
		}
		if a.Key == "fields" && a.Value.Kind() == slog.KindGroup {
			for _, f := range a.Value.Group() {
				if f.Key == key {
					out = f.Value.Resolve().String()
					return false
				}
			}
		}
		if a.Key == "counts" && a.Value.Kind() == slog.KindGroup {
			for _, f := range a.Value.Group() {
				if f.Key == key {
					out = f.Value.Resolve().String()
					return false
				}
			}
		}
		return true
	})
	return out
}
