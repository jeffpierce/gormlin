package main

import (
	"fmt"
	"reflect"
	"sync"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type remoteStateSink struct {
	fanout   *bridge.StateFanout
	observer seam.StateChangeSink
}

func (s remoteStateSink) Changed(topic seam.StateTopic, scope string, revision int64) {
	s.TryChanged(topic, scope, revision)
}
func (s remoteStateSink) TryChanged(topic seam.StateTopic, scope string, revision int64) bool {
	if s.observer != nil {
		s.observer.Changed(topic, scope, revision)
	}
	return s.fanout.TryChanged(topic, scope, revision)
}

type remoteStateSource struct {
	source      bridge.StateSource
	observer    seam.StateChangeSink
	unsubscribe *func()
}

func (s remoteStateSource) SetStateChangeSink(sink seam.StateChangeSink) {
	fanout := sink.(*bridge.StateFanout)
	combined := remoteStateSink{fanout: fanout, observer: s.observer}
	if config, ok := s.source.(configStateSource); ok {
		*s.unsubscribe = config.subscribe(combined)
		return
	}
	s.source.SetStateChangeSink(combined)
}

// initRemoteState binds every source once before native Publish or viewer admission.
// Call the returned cleanup after viewer transports and native startup are closed:
// fanout.Close joins in-flight posts, which require those transports to be unblocked.
func initRemoteState(deps *bridge.Deps) (func(), error) {
	if deps == nil || deps.StateFanout != nil {
		return nil, fmt.Errorf("remote state: dependencies missing or already initialized")
	}
	sources := make([]bridge.StateSource, 0, len(deps.StateSources))
	unsubs := make([]func(), len(deps.StateSources))
	for i, source := range deps.StateSources {
		if source == nil {
			return nil, fmt.Errorf("remote state: nil source at index %d", i)
		}
		v := reflect.ValueOf(source)
		switch v.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				return nil, fmt.Errorf("remote state: nil source at index %d", i)
			}
		}
		sources = append(sources, remoteStateSource{source: source, observer: deps.StateObserver, unsubscribe: &unsubs[i]})
	}
	fanout := bridge.NewStateFanout(deps.Log)
	if err := fanout.BindSources(sources); err != nil {
		return nil, fmt.Errorf("remote state: bind sources: %w", err)
	}
	deps.StateFanout = fanout
	var once sync.Once
	return func() {
		once.Do(func() {
			for _, unsubscribe := range unsubs {
				if unsubscribe != nil {
					unsubscribe()
				}
			}
			fanout.Close()
		})
	}, nil
}
