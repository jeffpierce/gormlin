package routing

// Pools saved before levels carried a tier (quick, standard or deep; an
// untagged member was standard) and no level. Read, such a member gets the
// matching level (quick 0, standard 1, deep 2) and the pool is reported once
// per process at INFO; the next save of any pool writes the levels.

type legacyMember struct {
	Member
	Tier string `json:"tier,omitempty"`
}

type legacyPool struct {
	Pool
	Members []legacyMember `json:"members"`
}

type legacyDocument struct {
	Pools       []legacyPool `json:"pools"`
	VendorOrder []string     `json:"vendor_order,omitempty"`
}

var levelOfTier = map[string]int{"quick": 0, "": 1, "standard": 1, "deep": 2}

// levelsFromLegacy returns the pools with every legacy tier read as a level.
// A tier this build does not know is left without a level, so Resolve refuses
// the pool naming the member instead of guessing.
func (s *Store) levelsFromLegacy(doc legacyDocument) []Pool {
	out := make([]Pool, 0, len(doc.Pools))
	for _, saved := range doc.Pools {
		pool := saved.Pool
		pool.Members = make([]Member, 0, len(saved.Members))
		mapped := map[string]int{}
		for _, m := range saved.Members {
			member := m.Member
			if member.Level == nil {
				if level, ok := levelOfTier[m.Tier]; ok {
					member.Level = LevelPtr(level)
					mapped[m.Tier]++
				}
			}
			pool.Members = append(pool.Members, member)
		}
		if len(mapped) > 0 && !s.legacyReported[pool.ID] {
			if s.legacyReported == nil {
				s.legacyReported = map[string]bool{}
			}
			s.legacyReported[pool.ID] = true
			s.log.Info("routing: pool tiers read as levels", "receipt", true, "pool_id", pool.ID, "pool", pool.Name,
				"quick_to_0", mapped["quick"], "standard_to_1", mapped["standard"]+mapped[""], "deep_to_2", mapped["deep"],
				"effect", "the next pool save writes the levels")
		}
		out = append(out, pool)
	}
	return out
}
