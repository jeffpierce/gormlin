package computeruse

import (
	"io"
	"log/slog"
	"os"
	"testing"
)

// Without a secure tab Gormlin's own windows are read and listed like any
// other window. While one is open, a read of a Gormlin window is refused with
// the secure cause, its foreground title is withheld and the listing drops it.
func TestOwnWindowsFollowSecureProbe(t *testing.T) {
	s := &Service{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	own := Window{ID: "w1", ProcessID: uint32(os.Getpid()), Title: "ZZPSEUDO7731"}

	read := Response{OK: true, Window: &own, ForegroundWindow: &own, Windows: []Window{own}}
	if s.hideOwnWindows(Request{Action: "inspect"}, &read) || !read.OK || read.Window == nil ||
		read.ForegroundWindow == nil || len(read.Windows) != 1 {
		t.Fatalf("no secure tab: own window refused or hidden: %+v", read)
	}

	s.SetSecureProbe(func() bool { return true })
	listing := Response{OK: true, ForegroundWindow: &own, Windows: []Window{own}}
	if s.hideOwnWindows(Request{Action: "windows"}, &listing) {
		t.Fatal("secure tab: a listing was replaced by a refusal")
	}
	if listing.ForegroundWindow != nil || len(listing.Windows) != 0 {
		t.Fatalf("secure tab: own window still listed: %+v", listing)
	}
	single := Response{OK: true, Window: &own}
	if !s.hideOwnWindows(Request{Action: "inspect"}, &single) || single.Cause != "secure_tab_capture_refused" {
		t.Fatalf("secure tab: cause %q", single.Cause)
	}
}
