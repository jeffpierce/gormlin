package palace

// engine_review_walk_test.go — helpers for engine_review_invariant_test.go: a
// deep read of everything a published engine reaches, and the engines the
// Store has published now.

// reviewWalk reads everything an engine reaches, the way a concurrent view
// reader could, and returns a checksum so nothing is optimised away.
func reviewWalk(snap *snapshotData) float64 {
	sum := float64(snap.NextID + int64(snap.GraphRevision) + int64(snap.AppliedWALSequence) + int64(len(snap.Name+snap.PersistenceLineageID)))
	for id, m := range snap.Memories {
		if m == nil {
			continue
		}
		sum += float64(id + m.ID + int64(len(m.Subject)+len(m.Content)+len(m.MemoryType)+len(m.EmbedModel)) + m.AccessCount)
		for _, v := range m.Vector {
			sum += float64(v)
		}
		for _, list := range [][]string{m.Keywords, m.Tags, m.Project, m.AllowedInstances} {
			for _, s := range list {
				sum += float64(len(s))
			}
		}
		if m.CreatedBy != nil {
			sum += float64(len(m.CreatedBy.Kind))
		}
		if m.UpdatedBy != nil {
			sum += float64(len(m.UpdatedBy.Kind))
		}
		if m.ExpiresAt != nil {
			sum += float64(m.ExpiresAt.Unix())
		}
		sum += float64(m.UpdatedAt.UnixNano()%1000) + float64(len(m.SourceContext))
	}
	for _, index := range []map[int64][]*Edge{snap.OutEdges, snap.InEdges} {
		for _, edges := range index {
			for _, e := range edges {
				if e == nil {
					continue
				}
				sum += float64(e.SourceID+e.TargetID) + e.Strength + float64(len(e.RelationType)+int(e.Class))
				for k := range e.Metadata {
					sum += float64(len(k))
				}
				if e.AuthoredBy != nil {
					sum += float64(len(e.AuthoredBy.Kind))
				}
			}
		}
	}
	for k, v := range snap.BrowserImports {
		sum += float64(len(k) + len(v.VerifiedAt) + int(v.MemoryID))
	}
	for k, v := range snap.InstructionSnapshots {
		sum += float64(len(k) + len(v.Content))
	}
	for k, v := range snap.EmbeddingReceipts {
		sum += float64(len(k) + len(v.SavedAt) + v.Profile.Dimensions)
		if v.Writer != nil {
			sum += float64(len(v.Writer.Kind))
		}
	}
	for k, v := range snap.AutoEmbeds {
		sum += float64(k) + float64(len(v.State+v.Cause+v.UpdatedAt))
	}
	for k, run := range snap.IndexRuns {
		sum += float64(len(k)+len(run.State)+run.Pending+run.Succeeded) + float64(run.Revision)
		for id, target := range run.Targets {
			sum += float64(id) + float64(len(target.State+target.UpdatedAt))
		}
		for id, issue := range run.Issues {
			sum += float64(id) + float64(len(issue.Code))
		}
	}
	for k, v := range snap.GraphReceipts {
		sum += float64(len(k)+len(v.SavedAt)) + float64(v.Added)
	}
	return sum
}

func reviewPublished(store *Store, names []string) map[string]*snapshotData {
	store.mu.Lock()
	defer store.mu.Unlock()
	out := map[string]*snapshotData{}
	for _, name := range names {
		if p := store.published[name]; p != nil {
			out[name] = p.snap
		}
	}
	return out
}
