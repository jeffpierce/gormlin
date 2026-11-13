package main

import (
	"log/slog"
	"strings"
)

// noteNativeAlertStart levels a native alert sink start failure. A build with
// no native toast sink (Linux: no OS notification or launcher badge sender
// exists there) reports it unavailable at INFO, with its effect stated: in-app
// alerts still deliver. Any other failure loses native alerts.
func noteNativeAlertStart(log *slog.Logger, startErr error) {
	if startErr == nil {
		return
	}
	if strings.HasPrefix(startErr.Error(), "alerts: native toast sink unavailable") {
		log.Info("alerts native delivery unavailable", "module", "alerts", "receipt", true, "error_type", "sink_start",
			"effect", "in_app_alerts_only", "error", startErr.Error())
		return
	}
	log.Warn("alerts native delivery failed to start", "module", "alerts", "error_type", "sink_start",
		"effect", "native_alerts_not_delivered", "error", startErr.Error())
}
