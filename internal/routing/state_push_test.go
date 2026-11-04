package routing

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

type poolChanges struct{ seen []string }

func (p *poolChanges) Changed(topic seam.StateTopic, scope string, _ int64) {
	p.seen = append(p.seen, string(topic)+"/"+scope)
}

// A pool edit can change what an agent preference or default resolves to, so it moves every conversation's choice.
func TestPoolEditsMoveEveryConversationsModelChoice(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(settingsfile.New(files, nil), nil)
	rec := &poolChanges{}
	store.SetStateChangeSink(rec)
	saved, err := store.Save(context.Background(), samplePool())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(context.Background(), saved.ID); err != nil {
		t.Fatal(err)
	}
	if len(rec.seen) != 2 || rec.seen[0] != "conversation.model_choice/*" || rec.seen[1] != "conversation.model_choice/*" {
		t.Fatalf("seen = %v, want a model_choice push for the save and for the delete", rec.seen)
	}
}
