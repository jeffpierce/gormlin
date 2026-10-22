package main

import (
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/introspect"
)

func registerIntrospectThinking(registry *tools.Registry, store *conversation.Store) {
	transcript := introspect.TranscriptReader{Store: store}
	controller := introspect.NewController(introspect.Sources{
		Live:       introspect.LiveWorkingReader{Transcript: transcript, Working: store},
		Transcript: transcript,
	})
	introspect.Register(registry, controller)
}
