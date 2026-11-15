package nativeui

import (
	"context"
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestPortalResponseContract(t *testing.T) {
	for _, tc := range []struct {
		name              string
		status            uint32
		uris              []string
		want              string
		cancelled, failed bool
	}{
		{"encoded path", 0, []string{"file:///tmp/a%20b"}, "/tmp/a b", false, false},
		{"local host", 0, []string{"file://localhost/tmp/codex"}, "/tmp/codex", false, false},
		{"cancel", 1, nil, "", true, false},
		{"dismissed", 2, nil, "", false, true},
		{"multiple", 0, []string{"file:///tmp/a", "file:///tmp/b"}, "", false, true},
		{"remote", 0, []string{"file://server/tmp/a"}, "", false, true},
		{"web", 0, []string{"https://example.test/a"}, "", false, true},
		{"nul", 0, []string{"file:///tmp/a%00b"}, "", false, true},
		{"relative", 0, []string{"file:a"}, "", false, true},
		{"query", 0, []string{"file:///tmp/a?x"}, "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []any{tc.status, map[string]dbus.Variant{"uris": dbus.MakeVariant(tc.uris)}}
			path, cancelled, err := decodePortalResponse(body)
			if path != tc.want || cancelled != tc.cancelled || (err != nil) != tc.failed {
				t.Fatalf("got %q %v %v", path, cancelled, err)
			}
		})
	}
	for _, body := range [][]any{nil, {uint32(0)}, {"0", nil}, {uint32(0), map[string]dbus.Variant{}}, {uint32(0), "bad"}} {
		if _, _, err := decodePortalResponse(body); err == nil {
			t.Fatalf("accepted malformed response %#v", body)
		}
	}
}

func TestPortalResponseLifecycle(t *testing.T) {
	path := dbus.ObjectPath("/request/ours")
	signal := func(p dbus.ObjectPath) *dbus.Signal {
		return &dbus.Signal{Path: p, Name: portalRequestInterface + ".Response", Body: []any{uint32(0), map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"file:///tmp/codex"})}}}
	}
	queue := make(chan *dbus.Signal, 2)
	queue <- signal("/request/other")
	queue <- signal(path)
	got, cancelled, err := waitPortalResponse(context.Background(), queue, path)
	if got != "/tmp/codex" || cancelled || err != nil {
		t.Fatalf("queued response: %q %v %v", got, cancelled, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	queue <- signal(path)
	got, cancelled, err = waitPortalResponse(ctx, queue, path)
	if got != "" || !cancelled || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled response published: %q %v %v", got, cancelled, err)
	}
	closed := make(chan *dbus.Signal)
	close(closed)
	if _, _, err = waitPortalResponse(context.Background(), closed, path); err == nil {
		t.Fatal("bus close accepted")
	}
}

func TestPickerBufferBound(t *testing.T) {
	b := &pickerBuffer{limit: 4}
	if n, err := b.Write([]byte("1234")); n != 4 || err != nil {
		t.Fatalf("bounded write %d %v", n, err)
	}
	if n, err := b.Write([]byte("5")); n != 0 || err == nil || b.String() != "1234" {
		t.Fatalf("overflow retained %d %v %q", n, err, b.String())
	}
}
