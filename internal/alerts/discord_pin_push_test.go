package alerts

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type pinProbe struct {
	store *Store
	mu    sync.Mutex
	got   []string
	held  int
}

func (p *pinProbe) Changed(topic seam.StateTopic, scope string, _ int64) {
	locked := !p.store.mu.TryLock()
	if !locked {
		p.store.mu.Unlock()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, string(topic)+"/"+scope)
	if locked {
		p.held++
	}
}

func (p *pinProbe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.got)
}

// The Discord pin writes that append no delivery line (a new pending pin, a cause noted on it, a skipped-disabled
// mark, priming at startup) change what the alert list shows, so each pushes alerts once, after s.mu is released; a
// write that changes nothing pushes nothing.
func TestDiscordPinWritesPushAlerts(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	probe := &pinProbe{store: s}
	s.SetStateChangeSink(probe)
	dest := seam.DiscordDestination{IntegrationID: "i1", BotID: "b1", OperatorID: "op", DMChannelID: "123", BindingRev: 2, ConfigRev: 3}
	step := func(name string, want int) {
		t.Helper()
		if got := probe.count(); got != want {
			t.Fatalf("%s: %d pushes, want %d (%v)", name, got, want, probe.got)
		}
	}
	if _, err = s.PinDiscordNotification(ctx, "hold:j1", dest); err != nil {
		t.Fatal(err)
	}
	step("new pin", 1)
	if _, err = s.PinDiscordNotification(ctx, "hold:j1", dest); err != nil {
		t.Fatal(err)
	}
	step("same pin again", 1)
	if err = s.NoteDiscordNotification(ctx, "hold:j1", "rate limited"); err != nil {
		t.Fatal(err)
	}
	step("cause noted", 2)
	if err = s.MarkDiscordNotification(ctx, "hold:j1", dest, "skipped_disabled", "Discord alerts are off"); err != nil {
		t.Fatal(err)
	}
	step("marked skipped_disabled", 3)
	if err = s.MarkDiscordNotification(ctx, "hold:j1", dest, "skipped_disabled", "again"); err != nil {
		t.Fatal(err)
	}
	step("mark of a pin that is no longer pending", 3)
	if probe.held != 0 {
		t.Fatalf("%d pushes ran while s.mu was held", probe.held)
	}
}
