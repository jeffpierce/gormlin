//go:build !palacescale

package palace

// corpusinc_review_ops_test.go — corpusinc_review (gormlin_bugs:580): one
// random real write in the reviewer's world (corpusinc_review_world_test.go).

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var crRelations = []RelationType{RelationSupersedes, RelationDuplicateOf, RelationRelatesTo, RelationAmends, RelationContradicts}

// write runs one random write and names it.
func (w *crWorld) write() string {
	db := crDBs[0]
	if w.r.IntN(10) < 3 {
		db = crDBs[1]
	}
	if len(w.ids[db]) < 5 {
		return w.saveNew(db)
	}
	switch op := w.r.IntN(22); op {
	case 0, 1, 2:
		return w.saveNew(db)
	case 3:
		return w.rewrite(db, w.pick(db), "fresh")
	case 4:
		return w.rewrite(db, w.pick(db), "meta")
	case 5:
		return w.rewrite(db, w.pick(db), "same")
	case 6:
		return w.rewrite(db, w.pick(db), "archive")
	case 7:
		return w.rewrite(db, w.pick(db), "labels")
	case 8:
		return w.edit(db, w.pick(db))
	case 9:
		return w.remove(db)
	case 10:
		id := w.pick(db)
		receipt, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "copy_forward", Memory: seam.PalaceMemory{ID: id}})
		if err == nil {
			w.ids[db] = append(w.ids[db], receipt.Memory.ID)
		}
		return fmt.Sprintf("copy_forward %s:%d (%v)", db, id, err)
	case 11:
		return w.supersede(db)
	case 12:
		return w.embed(db, w.pick(db), w.r.IntN(3) == 0)
	case 13, 14:
		return w.link(db, w.pick(db), w.pick(db), crRelations[w.r.IntN(len(crRelations))])
	case 15:
		return w.unlink(db)
	case 16:
		if err := w.store.checkpointOffLock(db, "corpusinc_review"); err != nil {
			w.t.Errorf("checkpoint %s: %v", db, err)
		}
		return "checkpoint " + db
	case 17:
		var burst []string
		for range 2 + w.r.IntN(5) {
			burst = append(burst, w.write())
		}
		return "burst [" + strings.Join(burst, "; ") + "]"
	case 18:
		if w.r.IntN(3) != 0 {
			return w.saveNew(db)
		}
		w.rev++
		if w.r.IntN(2) == 0 {
			w.model = map[string]string{"cr-embed:latest": "cr-embed:v2", "cr-embed:v2": "cr-embed:latest"}[w.model]
		}
		w.configure()
		w.counts["config"]++
		return fmt.Sprintf("configure revision %d model %s", w.rev, w.model)
	case 19:
		return w.touch(db)
	default:
		return w.rewrite(db, w.pick(db), "fresh")
	}
}

// rewrite saves id again: fresh text, the same text with other metadata, the
// very same fields, the archive flag flipped, or new labels with the content
// kept.
func (w *crWorld) rewrite(db string, id int64, how string) string {
	m, ok := w.stored(db, id)
	if !ok {
		return fmt.Sprintf("rewrite %s:%d skipped (gone)", db, id)
	}
	in := seam.PalaceMemoryMutation{Action: "save", Memory: seam.PalaceMemory{ID: id, MemoryType: m.MemoryType, Subject: m.Subject,
		Content: m.Content, Keywords: m.Keywords, Tags: m.Tags, Foundational: m.Foundational, Archived: m.IsArchived}}
	switch how {
	case "fresh":
		in.Memory = w.freshMemory(id)
	case "meta":
		in.Memory.MemoryType, in.Memory.Foundational = []string{"note", "fact", "pokemon"}[w.r.IntN(3)], !m.Foundational
	case "archive":
		in.Memory.Archived = !m.IsArchived
	case "labels":
		in.Memory.Content, in.KeepContent = "", true
		in.Memory.Keywords, in.Memory.Tags = w.labels(4), w.labels(3)
	}
	_, err := w.mutate(db, in)
	return fmt.Sprintf("rewrite(%s) %s:%d (%v)", how, db, id, err)
}

func (w *crWorld) edit(db string, id int64) string {
	m, ok := w.stored(db, id)
	if !ok || m.Content == "" {
		return fmt.Sprintf("edit %s:%d skipped", db, id)
	}
	search := m.Content
	if fields := strings.Fields(m.Content); len(fields) > 1 && w.r.IntN(2) == 0 {
		search = fields[w.r.IntN(len(fields))] // refused unless it matches exactly once
	}
	replace := w.text(1 + w.r.IntN(3))
	_, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "edit", Memory: seam.PalaceMemory{ID: id},
		Edits: []seam.PalaceMemoryEdit{{Search: search, Replace: &replace}}})
	return fmt.Sprintf("edit %s:%d (%v)", db, id, err)
}

func (w *crWorld) remove(db string) string {
	at := w.r.IntN(len(w.ids[db]))
	id := w.ids[db][at]
	w.ids[db] = append(w.ids[db][:at], w.ids[db][at+1:]...)
	_, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "delete", Memory: seam.PalaceMemory{ID: id}})
	return fmt.Sprintf("delete %s:%d (%v)", db, id, err)
}

// supersede is the operator's supersession: a copy forward with new text
// that supersedes the original (excluded under authority intent current).
func (w *crWorld) supersede(db string) string {
	old := w.pick(db)
	receipt, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "copy_forward", Memory: seam.PalaceMemory{ID: old}})
	if err != nil {
		return fmt.Sprintf("supersede %s:%d refused (%v)", db, old, err)
	}
	next := receipt.Memory.ID
	w.ids[db] = append(w.ids[db], next)
	m := w.freshMemory(next)
	m.Archived = false
	_, err = w.mutate(db, seam.PalaceMemoryMutation{Action: "save", Memory: m})
	return fmt.Sprintf("supersede %s:%d by %d (%v) %s", db, old, next, err, w.link(db, next, old, RelationSupersedes))
}

func (w *crWorld) embed(db string, id int64, newSalt bool) string {
	if newSalt {
		w.emb.salt.Add(1)
	}
	w.n++
	_, err := w.store.EmbedMemory(w.ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("cr-embed-%d", w.n), Database: db, MemoryID: id})
	w.counts[fmt.Sprintf("embed err=%v", err != nil)]++
	return fmt.Sprintf("embed %s:%d salt=%d (%v)", db, id, w.emb.salt.Load(), err)
}

func (w *crWorld) link(db string, from, to int64, relation RelationType) string {
	w.n++
	strength := 0.25 + w.r.Float64()
	_, err := w.store.MutateGraph(w.ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("cr-link-%d", w.n), Database: db,
		Action: "link", SourceID: from, TargetID: to, RelationType: string(relation), Strength: &strength,
		Bidirectional: relation == RelationRelatesTo && w.r.IntN(2) == 0})
	if err == nil {
		w.links[db] = append(w.links[db], crLink{from: from, to: to, relation: relation})
	}
	return fmt.Sprintf("link %s:%d %s %d (%v)", db, from, relation, to, err)
}

func (w *crWorld) unlink(db string) string {
	if len(w.links[db]) == 0 {
		return w.link(db, w.pick(db), w.pick(db), crRelations[w.r.IntN(len(crRelations))])
	}
	at := w.r.IntN(len(w.links[db]))
	l := w.links[db][at]
	w.links[db] = append(w.links[db][:at], w.links[db][at+1:]...)
	w.n++
	_, err := w.store.MutateGraph(w.ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("cr-unlink-%d", w.n), Database: db,
		Action: "unlink", SourceID: l.from, TargetID: l.to, RelationType: string(l.relation)})
	return fmt.Sprintf("unlink %s:%d %s %d (%v)", db, l.from, l.relation, l.to, err)
}
