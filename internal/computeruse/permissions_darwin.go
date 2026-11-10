//go:build darwin && cgo

package computeruse

/*
#include "permissions_mac.h"
*/
import "C"

import "log/slog"

// RequestOSPermissions asks macOS for every computer-use permission Gormlin lacks and logs which
// are granted. Gormlin calls it once at launch, from the app's own process, so macOS names
// Gormlin in each prompt and no computer-use action has to fail first.
func RequestOSPermissions(log *slog.Logger) {
	granted := int(C.cu_mac_request_permissions())
	has := func(bit int) bool { return granted&bit != 0 }
	all := C.CU_PERM_SCREEN_RECORDING | C.CU_PERM_ACCESSIBILITY | C.CU_PERM_INPUT_MONITORING | C.CU_PERM_POST_EVENTS
	log.Info("computer use permissions at launch", "module", "computer",
		"screen_recording", has(C.CU_PERM_SCREEN_RECORDING), "accessibility", has(C.CU_PERM_ACCESSIBILITY),
		"input_monitoring", has(C.CU_PERM_INPUT_MONITORING), "post_events", has(C.CU_PERM_POST_EVENTS),
		"asked_for_missing", granted != all)
}
