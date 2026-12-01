package capture

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestUndecodableResponseLogsBoundedDebugPrefix(t *testing.T) {
	var out bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prior) })
	logUndecodableResponse([]byte("bad response"))
	line := out.String()
	if !strings.Contains(line, "browser capture worker response undecodable") || !strings.Contains(line, "response_bytes=12") || !strings.Contains(line, "response_prefix_hex=62616420726573706f6e7365") {
		t.Fatalf("decode diagnostics: %s", line)
	}
}
