package palace

import "errors"

// Close retires registered similarity data without holding the Store mutex,
// and stops the citation retry loop (its pending rows are in the catalog file
// and resume on the next Open).
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.similarityMu.Lock()
	if s.similarityClosed {
		s.similarityMu.Unlock()
		return nil
	}
	s.similarityClosed = true
	if s.citeStop != nil {
		close(s.citeStop)
	}
	projections := s.similarityProjections
	s.similarityProjections = nil
	s.similarityMu.Unlock()
	var err error
	for p := range projections {
		err = errors.Join(err, p.Close())
	}
	return err
}

func (s *Store) registerSimilarityProjection(p *SimilarityProjection) bool {
	s.similarityMu.Lock()
	defer s.similarityMu.Unlock()
	if s.similarityClosed {
		return false
	}
	if s.similarityProjections == nil {
		s.similarityProjections = make(map[*SimilarityProjection]struct{})
	}
	s.similarityProjections[p] = struct{}{}
	return true
}

func (s *Store) unregisterSimilarityProjection(p *SimilarityProjection) {
	s.similarityMu.Lock()
	delete(s.similarityProjections, p)
	s.similarityMu.Unlock()
}
