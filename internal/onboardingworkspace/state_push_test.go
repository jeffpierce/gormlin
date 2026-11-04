package onboardingworkspace

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type pickerSink struct {
	mu   sync.Mutex
	seen []string
}

func (p *pickerSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen = append(p.seen, string(topic)+"/"+scope)
}

// The folder picker's result is one host event when the native dialog closes; the page no longer polls for it.
func TestClosedPickerIsPushedWithItsCommandID(t *testing.T) {
	initial := t.TempDir()
	m := pickerManager(t, initial, func(context.Context, string) (string, bool, error) { return initial, false, nil })
	sink := &pickerSink{}
	m.SetStateChangeSink(sink)
	if _, err := m.Choose(context.Background(), "pick-1"); err != nil {
		t.Fatal(err)
	}
	m.wg.Wait()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.seen) != 1 || sink.seen[0] != "workspace_picker/pick-1" {
		t.Fatalf("seen = %v, want one workspace_picker push scoped to the command id", sink.seen)
	}
}
