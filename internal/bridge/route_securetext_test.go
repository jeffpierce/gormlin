package bridge

import (
	"io"
	"log/slog"
	"testing"
)

func TestSecureTextReportReachesTheHost(t *testing.T) {
	r := &Router{}
	if r.routeFor(SchemaBrowserSecureText) == nil {
		t.Fatal("gormlin.browser.secure_text.v1 has no route: the window would never go back into screen capture")
	}
	if _, ok := schemaTable[KindEvent][SchemaBrowserSecureText]; !ok {
		t.Fatal("gormlin.browser.secure_text.v1 is not an accepted event")
	}
	var got []uint64
	deps := Deps{SecureTextRendered: func(seq uint64) { got = append(got, seq) }}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r.routeSecureText(Envelope{Kind: KindEvent, SchemaVersion: SchemaBrowserSecureText, Payload: []byte(`{"seq":42}`)}, deps, log)
	if len(got) != 1 || got[0] != 42 {
		t.Fatalf("handler got %v, want [42]", got)
	}
	// Unwired: dropped without a panic; nothing releases the exclusion.
	r.routeSecureText(Envelope{Kind: KindEvent, SchemaVersion: SchemaBrowserSecureText, Payload: []byte(`{"seq":43}`)}, Deps{}, log)
}

func TestSecureTextReportIsAllowedWhileTheWindowCloses(t *testing.T) {
	env := Envelope{Kind: KindEvent, SchemaVersion: SchemaBrowserSecureText, Payload: []byte(`{"seq":1}`)}
	if !closeSafeRequest(env) {
		t.Fatal("a close in progress must not stop the shell's report, or the window stays out of capture while it closes")
	}
}
