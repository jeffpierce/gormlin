package appserver

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestCompactionRejectionDiagnosticIsBoundedAndMethodSpecific(t *testing.T) {
	var output bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(prior) })
	logRequestRejection(7, MethodThreadCompactStart, rpcError{Code: -32600, Message: "opaque private server detail"})
	line := output.String()
	if !strings.Contains(line, "method=thread/compact/start") || !strings.Contains(line, "rpc:-32600") || !strings.Contains(line, "context_compaction_rejected") {
		t.Fatalf("missing bounded compaction refusal fields: %q", line)
	}
	if strings.Contains(line, "opaque private server detail") {
		t.Fatalf("raw provider rejection detail leaked into diagnostic: %q", line)
	}
}
