//go:build darwin && cgo

package computeruse

/*
#include <stdlib.h>
#include "permissions_mac.h"
*/
import "C"

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// macOS files a permission under the app's bundle identifier together with the code identity
// it was granted to. Gormlin is ad-hoc signed, so every build is a new identity: after an
// install the earlier build's rows remain, their switches in System Settings read "on", and
// they grant this build nothing. Until the row is removed, switching it on again does nothing.
// A permission this build does not hold has no row worth keeping, so each one is reset at
// launch; macOS then lists Gormlin afresh when the operator opens that permission.
// Cost: a permission the operator switched off on purpose is listed again as not yet decided.
var permissionServices = [...]struct {
	bit      int
	services []string
}{
	{PermScreenRecording, []string{"ScreenCapture"}},
	{PermAccessibility, []string{"Accessibility", "PostEvent"}},
	{PermInputMonitoring, []string{"ListenEvent"}},
}

// resetMissingPermissions runs `tccutil reset <service> <bundle identifier>` for every service
// behind a permission bit that is not in granted, and logs each outcome.
func resetMissingPermissions(log *slog.Logger, granted int) {
	raw := C.cu_mac_bundle_identifier()
	if raw == nil {
		log.Warn("computer use permissions not reset", "module", "computer", "cause", "this process has no bundle identifier",
			"effect", "a switch left on by an earlier build still shows in System Settings and grants nothing")
		return
	}
	defer C.free(unsafe.Pointer(raw))
	bundle := C.GoString(raw)
	for _, permission := range permissionServices {
		if granted&permission.bit != 0 {
			continue
		}
		for _, service := range permission.services {
			ctx, cancel := context.WithTimeout(context.Background(), permissionReadLimit)
			var reported bytes.Buffer
			command := procspawn.CommandContext(ctx, "/usr/bin/tccutil", "reset", service, bundle)
			command.Stdout, command.Stderr = &reported, &reported
			err := command.Run()
			cancel()
			if err != nil {
				log.Warn("computer use permission not reset", "module", "computer", "service", service, "bundle", bundle,
					"cause", err.Error(), "reported", strings.TrimSpace(reported.String()),
					"effect", "a switch left on by an earlier build may still show in System Settings and grant nothing")
				continue
			}
			log.Info("computer use permission reset", "module", "computer", "receipt", true, "service", service, "bundle", bundle)
		}
	}
}
