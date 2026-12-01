package palace

import "errors"

// Close retires registered similarity data without holding the Store mutex.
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
	projections := s.similarityProjections
	s.similarityProjections, s.similarityPrimary = nil, nil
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
	s.similarityPrimary = p
	return true
}

func (s *Store) unregisterSimilarityProjection(p *SimilarityProjection) {
	s.similarityMu.Lock()
	delete(s.similarityProjections, p)
	if s.similarityPrimary == p {
		s.similarityPrimary = nil
		for other := range s.similarityProjections {
			s.similarityPrimary = other
			break
		}
	}
	s.similarityMu.Unlock()
}
