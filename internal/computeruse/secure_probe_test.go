package computeruse

import (
	"io"
	"log/slog"
	"os"
	"testing"
)

// While a secure tab exists, a Gormlin window is refused with the secure cause
// and its foreground title is withheld; without one the older cause stands.
func TestOwnWindowRefusalFollowsSecureProbe(t *testing.T) {
	s := &Service{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if got := s.ownWindowRefusal("inspect", "w1").Cause; got != "target_window_is_gormlin" {
		t.Fatalf("no secure tab: cause %q", got)
	}
	s.SetSecureProbe(func() bool { return true })
	if got := s.ownWindowRefusal("inspect", "w1").Cause; got != "secure_tab_capture_refused" {
		t.Fatalf("secure tab: cause %q", got)
	}
	own := &Window{ProcessID: uint32(os.Getpid()), Title: "ZZPSEUDO7731"}
	response := Response{OK: true, ForegroundWindow: own}
	s.hideOwnWindows(Request{Action: "windows"}, &response)
	if response.ForegroundWindow != nil {
		t.Fatal("own foreground window title still returned")
	}
}
