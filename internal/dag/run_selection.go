package dag

import "github.com/jeffpierce/gormlin/internal/seam"

// DecodeRunSelection reads the retained Jobs selection format: historical bare
// bindings and current binding/route-model envelopes share this decoder. It
// projects accepted history only; callers still qualify their own authority.
func DecodeRunSelection(raw string) (seam.WorkBindingIntent, *seam.RouteModelCoordinate, error) {
	selection, err := decodeDAGSelection(raw)
	return selection.Binding, selection.RouteModel, err
}
