package conversation

import (
	"bytes"
	"context"
	"os"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factRollover is written on a committed rollover's successor transcript. It
// is the one durable copy of the predecessor-to-successor link, the bootstrap
// the successor was seeded with and the Palace references. It is the first
// line of the successor's file: nothing of the successor exists on disk before
// the rollover is a transcript fact. Rollovers that
// have not committed end with the process; a committed one is rebuilt from
// this fact at boot.
const factRollover = "rollover"

type rolloverFact struct {
	View  seam.ContextRollover      `json:"view"`
	Start seam.ContextRolloverStart `json:"start"`
	// Title and TitleSource are the successor's meta, so boot can finish a
	// successor whose own facts did not land after this fact.
	Title       string `json:"title,omitempty"`
	TitleSource string `json:"title_source,omitempty"`
}

// rebuildCommittedRollovers refills the context hub's rollover books from the
// rollover facts of the transcripts in files, logging one receipt line.
func (s *Store) rebuildCommittedRollovers(ctx context.Context, files *TranscriptFiles) error {
	ids, err := files.ConversationIDs(ctx)
	if err != nil {
		return err
	}
	var facts []rolloverFact
	for _, id := range ids {
		path, _, pathErr := files.path(id)
		if pathErr != nil {
			continue
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Contains(raw, []byte(`"fact":"`+factRollover+`"`)) {
			continue
		}
		var fact rolloverFact
		found, factErr := files.ReadFact(ctx, id, factRollover, &fact)
		if factErr != nil {
			return factErr
		}
		if found && fact.View.Phase == "committed" && fact.View.Successor != nil {
			s.settleRolloverSuccessor(ctx, files, fact)
			facts = append(facts, fact)
		}
	}
	sort.Slice(facts, func(a, b int) bool { return facts[a].View.CreatedAt.Before(facts[b].View.CreatedAt) })
	hub.mu.Lock()
	rebuilt := 0
	for _, fact := range facts {
		id := fact.View.CommandID
		if _, exists := hub.rollovers[id]; exists {
			continue
		}
		start := fact.Start
		start.Writer = fact.View.Writer
		hub.rollovers[id] = &rolloverRecord{view: fact.View, start: start}
		hub.rolloverOrder = append(hub.rolloverOrder, id)
		hub.bootstraps[fact.View.Successor.ConversationID] = rolloverBootstrap{command: id, content: fact.View.Bootstrap}
		rebuilt++
	}
	hub.mu.Unlock()
	s.log.Info("conversation.context_rollover.rebuilt", "module", "conversation", "committed_rollovers", rebuilt)
	return nil
}
