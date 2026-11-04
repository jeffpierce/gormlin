package main

import (
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type topicRecorder struct {
	mu   sync.Mutex
	seen []string
}

func (r *topicRecorder) Changed(topic seam.StateTopic, scope string, _ int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, string(topic)+"/"+scope)
}

func (r *topicRecorder) has(want string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, item := range r.seen {
		if item == want {
			return true
		}
	}
	return false
}

// An agent definition's model default, the provider routes and the settings are all applied config, so applying a
// revision moves every conversation's effective model choice (the composer chip) as well as the DAG snapshot.
func TestAppliedConfigMovesEveryConversationsModelChoice(t *testing.T) {
	authority := config.NewAuthority(config.Defaults(), nil)
	rec := &topicRecorder{}
	configStateSource{authority: authority}.SetStateChangeSink(rec)
	if _, err := authority.ApplyDebugModules([]string{"browser"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"config/", "dag/", "conversation.model_choice/*"} {
		if !rec.has(want) {
			t.Fatalf("applied config did not report %q; saw %v", want, rec.seen)
		}
	}
}
