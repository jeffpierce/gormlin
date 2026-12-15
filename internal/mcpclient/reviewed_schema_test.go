package mcpclient

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewedSchemaDriftNeverCallsTheConnector(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(http.ResponseWriter, json.RawMessage, string) { sends.Add(1) }))
	rig.manager.SetReviewedSendRoutes([]ReviewedSendRoute{{
		Server: "fixture", Tool: "echo",
		InputSchemaSHA256: ReviewedSendSchemaDigest(json.RawMessage(`{"type":"object","required":["not-the-live-tool"]}`)),
		MatchesConfig:     func(seam.MCPServerConfig) bool { return true },
		Bind: func(context.Context, seam.MCPServerConfig, json.RawMessage) (ReviewedSendBinding, error) {
			t.Error("bound a route with schema drift")
			return ReviewedSendBinding{}, nil
		},
	}})
	err := rig.call(context.Background(), "echo")
	if err == nil || !strings.Contains(err.Error(), "unreviewed") || sends.Load() != 0 {
		t.Fatalf("schema mismatch returned %v with %d sends", err, sends.Load())
	}
}
