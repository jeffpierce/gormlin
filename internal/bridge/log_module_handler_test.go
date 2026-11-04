package bridge

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// One logfmt line must carry one module and one correlation_id, whichever way a route names its module.
func TestRouteLoggerCarriesOneModuleKey(t *testing.T) {
	var buf bytes.Buffer
	log := newRouteLogger(slog.New(slog.NewTextHandler(&buf, nil)), "bridge", "c1")
	log.Info("plain")
	log.Info("inline", "module", "ui.events")
	log.With("module", "ui.events", "principal_id", "p").Info("derived", "correlation_id", "c2")
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if strings.Count(line, "module=") != 1 || strings.Count(line, "correlation_id=") != 1 {
			t.Errorf("duplicate key in %q", line)
		}
	}
	if !strings.Contains(buf.String(), "module=ui.events correlation_id=c2") || strings.Contains(buf.String(), "module=bridge correlation_id=c2") {
		t.Errorf("unexpected shape: %s", buf.String())
	}
}
