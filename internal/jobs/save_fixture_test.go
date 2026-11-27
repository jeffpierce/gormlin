package jobs

// Legacy retained-record fixtures intentionally seed files without exercising
// public admission. Production writers use the mutation admission instead.
func (s *Store) save(b body) error { return s.writeBody(b, false, false, nil) }
