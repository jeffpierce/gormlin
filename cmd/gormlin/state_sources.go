package main

import (
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// configStateSource reports every applied configuration revision. The settings read, the DAG snapshot's agent list
// and configuration revision, and the composer's per-conversation settings all derive from the applied config.
type configStateSource struct{ authority *config.Authority }

func (c configStateSource) SetStateChangeSink(sink seam.StateChangeSink) {
	c.authority.Subscribe(func(snapshot config.Snapshot) {
		sink.Changed(seam.StateTopicConfig, seam.StateScopeGlobal, int64(snapshot.Revision))
		sink.Changed(seam.StateTopicDAG, seam.StateScopeGlobal, int64(snapshot.Revision))
	})
}
