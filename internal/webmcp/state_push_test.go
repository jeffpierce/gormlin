package webmcp

import (
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type probeSink struct {
	mu     sync.Mutex
	pushes []string
}

func (p *probeSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pushes = append(p.pushes, string(topic)+"/"+scope)
}

func (p *probeSink) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pushes)
}

func probeService() (*Service, *probeSink) {
	s := &Service{log: slog.New(slog.NewTextHandler(io.Discard, nil)), entries: map[int32]*entry{}, slots: map[int32]inboundRecord{},
		calls: map[string]*call{}, byTab: map[int32]*call{}, perTab: map[int32]int{}}
	sink := &probeSink{}
	s.SetStateChangeSink(sink)
	return s, sink
}

// Closing a tab that had a registry row changes what the WebMCP panel lists, so it pushes webmcp on the global scope
// once, after s.mu is released (the probe takes s.mu itself to prove it is free). A tab the registry never knew pushes
// nothing.
func TestTabClosedPushesWebMCPWhenRegistryChanged(t *testing.T) {
	s, sink := probeService()
	s.entries[7] = &entry{handle: 7, state: seam.WebMCPRegistryReady}
	s.sink.ref.Store(&stateSinkBox{sink: lockProbe{s: s, inner: sink}})
	s.TabClosed(7)
	if sink.count() != 1 || sink.pushes[0] != "webmcp/"+seam.StateScopeGlobal {
		t.Fatalf("pushes after closing a known tab: %v", sink.pushes)
	}
	if _, left := s.entries[7]; left {
		t.Fatal("entry survived TabClosed")
	}
	s.TabClosed(7)
	if sink.count() != 1 {
		t.Fatalf("closing an unknown tab pushed: %v", sink.pushes)
	}
}

func TestRendererGonePushesWebMCPWhenRegistryChanged(t *testing.T) {
	s, sink := probeService()
	s.entries[3] = &entry{handle: 3, state: seam.WebMCPRegistryReady}
	s.RendererGone(3)
	if sink.count() != 1 || sink.pushes[0] != "webmcp/"+seam.StateScopeGlobal {
		t.Fatalf("pushes after renderer gone: %v", sink.pushes)
	}
	s.RendererGone(99)
	if sink.count() != 1 {
		t.Fatalf("renderer gone for an unknown tab pushed: %v", sink.pushes)
	}
}

// lockProbe fails the test if the sink is called while s.mu is held.
type lockProbe struct {
	s     *Service
	inner *probeSink
}

func (l lockProbe) Changed(topic seam.StateTopic, scope string, rev int64) {
	if !l.s.mu.TryLock() {
		panic("webmcp state pushed while s.mu is held")
	}
	l.s.mu.Unlock()
	l.inner.Changed(topic, scope, rev)
}
