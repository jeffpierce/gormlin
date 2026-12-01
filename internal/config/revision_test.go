package config

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

func TestAuthorityAppliesDebugModules(t *testing.T) {
	var logs bytes.Buffer
	a := NewAuthority(Config{DebugModules: []string{"browser", "bridge"}},
		slog.New(slog.NewTextHandler(&logs, nil)))

	initial := a.Current()
	if initial.Revision != 1 {
		t.Fatalf("initial revision = %d, want 1", initial.Revision)
	}
	initial.Config.DebugModules[0] = "changed-outside-authority"
	if got := a.Current().Config.DebugModules[0]; got != "browser" {
		t.Fatalf("Current leaked its slice: got %q", got)
	}
	if _, err := a.ApplyDebugModules([]string{""}); err == nil {
		t.Fatal("ApplyDebugModules accepted an empty module name")
	}
	if after := a.Current(); after.Revision != 1 || after.Config.DebugModules[0] != "browser" {
		t.Fatalf("invalid apply changed authority: %#v", after)
	}

	var order []string
	var orderMu sync.Mutex
	thirdCalls := 0
	firstUnsubscribe := a.Subscribe(func(snapshot Snapshot) {
		orderMu.Lock()
		defer orderMu.Unlock()
		order = append(order, "first")
		snapshot.Config.DebugModules[0] = "changed-by-subscriber"
	})
	a.Subscribe(func(Snapshot) {
		orderMu.Lock()
		defer orderMu.Unlock()
		order = append(order, "panic")
		panic("subscriber failure")
	})
	a.Subscribe(func(snapshot Snapshot) {
		orderMu.Lock()
		defer orderMu.Unlock()
		order = append(order, "third")
		thirdCalls++
		wantRevision := uint64(thirdCalls + 1)
		wantModule := "config"
		if thirdCalls == 2 {
			wantModule = "diag"
		}
		if snapshot.Revision != wantRevision {
			t.Errorf("subscriber revision = %d, want %d", snapshot.Revision, wantRevision)
		}
		if got := snapshot.Config.DebugModules[0]; got != wantModule {
			t.Errorf("subscriber modules = %v, want [%s]", snapshot.Config.DebugModules, wantModule)
		}
	})

	mods := []string{"config"}
	got, err := a.ApplyDebugModules(mods)
	if err != nil {
		t.Fatalf("ApplyDebugModules() error = %v", err)
	}
	mods[0] = "changed-input"
	if got.Revision != 2 {
		t.Fatalf("applied revision = %d, want 2", got.Revision)
	}
	if got.Config.DebugModules[0] != "config" {
		t.Fatalf("applied modules = %v, want [config]", got.Config.DebugModules)
	}
	if current := a.Current(); current.Config.DebugModules[0] != "config" {
		t.Fatalf("subscriber or input mutation leaked: %v", current.Config.DebugModules)
	}

	orderMu.Lock()
	gotOrder := append([]string(nil), order...)
	orderMu.Unlock()
	if want := []string{"first", "panic", "third"}; !equalStrings(gotOrder, want) {
		t.Fatalf("subscriber order = %v, want %v", gotOrder, want)
	}
	if !strings.Contains(logs.String(), "module=config") ||
		!strings.Contains(logs.String(), "receipt=true") ||
		!strings.Contains(logs.String(), "revision=2") ||
		!strings.Contains(logs.String(), "field=DebugModules") {
		t.Fatalf("apply receipt missing from logs: %q", logs.String())
	}
	if !strings.Contains(logs.String(), "configuration subscriber panicked") {
		t.Fatalf("subscriber panic missing from logs: %q", logs.String())
	}

	firstUnsubscribe()
	if _, err := a.ApplyDebugModules([]string{"diag"}); err != nil {
		t.Fatalf("second ApplyDebugModules() error = %v", err)
	}
	orderMu.Lock()
	defer orderMu.Unlock()
	if gotOrder := order; !equalStrings(gotOrder, []string{"first", "panic", "third", "panic", "third"}) {
		t.Fatalf("subscriber calls after unsubscribe = %v", gotOrder)
	}
}

func TestAuthorityCurrentDuringApplyIsSafe(t *testing.T) {
	a := NewAuthority(Config{DebugModules: []string{"browser"}}, slog.New(slog.NewTextHandler(bytes.NewBuffer(nil), nil)))

	entered := make(chan struct{})
	release := make(chan struct{})
	a.Subscribe(func(Snapshot) {
		close(entered)
		<-release
	})

	applyDone := make(chan error, 1)
	go func() {
		_, err := a.ApplyDebugModules([]string{"bridge"})
		applyDone <- err
	}()
	<-entered

	var readers sync.WaitGroup
	for i := 0; i < 8; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for j := 0; j < 1000; j++ {
				snapshot := a.Current()
				if snapshot.Revision != 2 || snapshot.Config.DebugModules[0] != "bridge" {
					t.Errorf("Current during apply = %#v", snapshot)
					return
				}
			}
		}()
	}
	readers.Wait()
	close(release)
	if err := <-applyDone; err != nil {
		t.Fatalf("ApplyDebugModules() error = %v", err)
	}
}

func TestReadRevisionUsesLiveConfigurationForConfigFilePreview(t *testing.T) {
	a := NewAuthority(Defaults(), slog.New(slog.DiscardHandler))
	if _, err := a.ApplyDebugModules([]string{"bridge"}); err != nil {
		t.Fatal(err)
	}

	snapshot, err := a.ReadRevision(t.Context(), 1)
	if err != nil {
		t.Fatalf("config file preview refused the current settings after a revision change: %v", err)
	}
	if snapshot.Revision != 2 || len(snapshot.Config.DebugModules) != 1 || snapshot.Config.DebugModules[0] != "bridge" {
		t.Fatalf("preview snapshot = %#v, want live revision 2 with bridge debug module", snapshot)
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
