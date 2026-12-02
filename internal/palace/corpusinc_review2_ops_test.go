//go:build !palacescale

package palace

// corpusinc_review2_ops_test.go - one random real write in the second
// reviewer's world (corpusinc_review2_world_test.go): save, rewrite (new
// text, archive flip, labels only, metadata only), edit, delete, supersede,
// duplicate_of, link/unlink, embed (sometimes with new vectors for the same
// text), off-lock checkpoint, external file touch (the engine reloads: every
// record new), configuration change, and a hammer that rewrites one memory
// several times with the collector run between (address-reuse bait).

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var cr2Relations = []RelationType{RelationSupersedes, RelationDuplicateOf, RelationRelatesTo, RelationContradicts}

func (w *cr2World) mutate(db string, m seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	w.n++
	m.CommandID, m.Database = fmt.Sprintf("cr2-%d", w.n), db
	return w.store.MutateMemory(w.ctx, m)
}

func (w *cr2World) pick(db string) int64 { return w.ids[db][w.r.IntN(len(w.ids[db]))] }

func (w *cr2World) fresh(id int64) seam.PalaceMemory {
	return seam.PalaceMemory{ID: id, MemoryType: []string{"note", "fact", "star"}[w.r.IntN(3)], Subject: w.text(1 + w.r.IntN(3)),
		Content: w.text(1 + w.r.IntN(14)), Keywords: w.labels(3), Tags: w.labels(2), Foundational: w.r.IntN(8) == 0,
		Archived: w.r.IntN(5) == 0}
}

func (w *cr2World) save(db string) string {
	receipt, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "save", Memory: w.fresh(0)})
	if err == nil {
		w.ids[db] = append(w.ids[db], receipt.Memory.ID)
	}
	return fmt.Sprintf("save %s:%d (%v)", db, receipt.Memory.ID, err)
}

func (w *cr2World) write() string {
	db := cr2DBs[w.r.IntN(4)/3] // dex three times in four
	if len(w.ids[db]) < 6 {
		return w.save(db)
	}
	switch w.r.IntN(20) {
	case 0, 1:
		return w.save(db)
	case 2, 3:
		return w.rewrite(db, w.pick(db), w.r.IntN(4))
	case 4:
		return w.edit(db, w.pick(db))
	case 5:
		at := w.r.IntN(len(w.ids[db]))
		id := w.ids[db][at]
		w.ids[db] = append(w.ids[db][:at], w.ids[db][at+1:]...)
		_, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "delete", Memory: seam.PalaceMemory{ID: id}})
		return fmt.Sprintf("delete %s:%d (%v)", db, id, err)
	case 6:
		old := w.pick(db)
		receipt, err := w.mutate(db, seam.PalaceMemoryMutation{Action: "copy_forward", Memory: seam.PalaceMemory{ID: old}})
		if err != nil {
			return fmt.Sprintf("supersede %s:%d refused (%v)", db, old, err)
		}
		w.ids[db] = append(w.ids[db], receipt.Memory.ID)
		m := w.fresh(receipt.Memory.ID)
		m.Archived = false
		_, err = w.mutate(db, seam.PalaceMemoryMutation{Action: "save", Memory: m})
		return fmt.Sprintf("supersede %s:%d by %d (%v) %s", db, old, receipt.Memory.ID, err, w.link(db, receipt.Memory.ID, old, RelationSupersedes))
	case 7, 8:
		return w.link(db, w.pick(db), w.pick(db), cr2Relations[w.r.IntN(len(cr2Relations))])
	case 9:
		return w.unlink(db)
	case 10, 11:
		if w.r.IntN(3) == 0 {
			w.emb.salt.Add(1) // the same text embeds to a new vector
		}
		w.n++
		id := w.pick(db)
		_, err := w.store.EmbedMemory(w.ctx, seam.PalaceEmbedRequest{CommandID: fmt.Sprintf("cr2-embed-%d", w.n), Database: db, MemoryID: id})
		return fmt.Sprintf("embed %s:%d (%v)", db, id, err)
	case 12:
		if err := w.store.checkpointOffLock(db, "corpusinc_review2"); err != nil {
			w.t.Errorf("checkpoint %s: %v", db, err)
		}
		return "checkpoint " + db
	case 13:
		at := time.Now().Add(time.Duration(w.n+1) * time.Minute)
		if err := os.Chtimes(filepath.Join(w.dir, db+".gob"), at, at); err != nil {
			return "touch refused: " + err.Error()
		}
		w.stats["touch"]++
		return "touch " + db
	case 14:
		if w.r.IntN(4) != 0 {
			return w.save(db)
		}
		w.rev++
		if w.r.IntN(2) == 0 {
			w.model = map[string]string{"cr-embed:latest": "cr-embed:v2", "cr-embed:v2": "cr-embed:latest"}[w.model]
		}
		w.configure()
		return fmt.Sprintf("configure revision %d model %s", w.rev, w.model)
	case 15, 16:
		id, times := w.pick(db), 2+w.r.IntN(4)
		var steps []string
		for range times {
			steps = append(steps, w.rewrite(db, id, w.r.IntN(4)))
			runtime.GC()
		}
		w.stats["hammer"]++
		return "hammer [" + strings.Join(steps, "; ") + "]"
	case 17:
		var burst []string
		for range 2 + w.r.IntN(6) {
			burst = append(burst, w.write())
		}
		return "burst [" + strings.Join(burst, "; ") + "]"
	default:
		return w.rewrite(db, w.pick(db), 0)
	}
}

// rewrite saves id again: 0 new text, 1 archive flipped, 2 labels only (the
// content kept), 3 metadata only (indexed text unchanged).
func (w *cr2World) rewrite(db string, id int64, how int) string {
	view, err := w.store.AcquireView(w.ctx, db)
	if err != nil {
		w.t.Fatalf("view %s: %v", db, err)
	}
	m, ok := view.Memory(id)
	view.Release()
	if !ok {
		return fmt.Sprintf("rewrite %s:%d skipped (gone)", db, id)
	}
	in := seam.PalaceMemoryMutation{Action: "save", Memory: seam.PalaceMemory{ID: id, MemoryType: m.MemoryType, Subject: m.Subject,
		Content: m.Content, Keywords: m.Keywords, Tags: m.Tags, Foundational: m.Foundational, Archived: m.IsArchived}}
	switch how {
	case 0:
		in.Memory = w.fresh(id)
	case 1:
		in.Memory.Archived = !m.IsArchived
	case 2:
		in.Memory.Content, in.KeepContent = "", true
		in.Memory.Keywords, in.Memory.Tags = w.labels(4), w.labels(3)
	case 3:
		in.Memory.MemoryType, in.Memory.Foundational = "meta"+fmt.Sprint(w.n%3), !m.Foundational
	}
	_, err = w.mutate(db, in)
	return fmt.Sprintf("rewrite(%d) %s:%d (%v)", how, db, id, err)
}

func (w *cr2World) edit(db string, id int64) string {
	view, err := w.store.AcquireView(w.ctx, db)
	if err != nil {
		w.t.Fatalf("view %s: %v", db, err)
	}
	m, ok := view.Memory(id)
	view.Release()
	if !ok || m.Content == "" {
		return fmt.Sprintf("edit %s:%d skipped", db, id)
	}
	replace := w.text(1 + w.r.IntN(4))
	_, err = w.mutate(db, seam.PalaceMemoryMutation{Action: "edit", Memory: seam.PalaceMemory{ID: id},
		Edits: []seam.PalaceMemoryEdit{{Search: m.Content, Replace: &replace}}})
	return fmt.Sprintf("edit %s:%d (%v)", db, id, err)
}

func (w *cr2World) link(db string, from, to int64, relation RelationType) string {
	w.n++
	strength := 0.1 + w.r.Float64()
	_, err := w.store.MutateGraph(w.ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("cr2-link-%d", w.n), Database: db,
		Action: "link", SourceID: from, TargetID: to, RelationType: string(relation), Strength: &strength,
		Bidirectional: relation == RelationRelatesTo && w.r.IntN(2) == 0})
	if err == nil {
		w.links[db] = append(w.links[db], cr2Link{from: from, to: to, relation: relation})
	}
	return fmt.Sprintf("link %s:%d %s %d (%v)", db, from, relation, to, err)
}

func (w *cr2World) unlink(db string) string {
	if len(w.links[db]) == 0 {
		return w.link(db, w.pick(db), w.pick(db), cr2Relations[w.r.IntN(len(cr2Relations))])
	}
	at := w.r.IntN(len(w.links[db]))
	l := w.links[db][at]
	w.links[db] = append(w.links[db][:at], w.links[db][at+1:]...)
	w.n++
	_, err := w.store.MutateGraph(w.ctx, seam.PalaceGraphMutation{CommandID: fmt.Sprintf("cr2-unlink-%d", w.n), Database: db,
		Action: "unlink", SourceID: l.from, TargetID: l.to, RelationType: string(l.relation)})
	return fmt.Sprintf("unlink %s:%d %s %d (%v)", db, l.from, l.relation, l.to, err)
}
