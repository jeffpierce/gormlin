package credentialauthority

import "errors"

// LoadLatest returns the session kept most recently for a sign-in, whatever
// external record it was derived from, with that record's baseline. It serves
// the one case where no external record exists to certify a baseline: the
// external sign-in has gone blank. A response kept in this process supersedes
// disk; an unreadable durable row might be newer than the readable ones, so
// with one unreadable the answer is the error. The caller owns the copy.
func (s *OAuthBundleStore) LoadLatest(c OAuthCoordinate) ([]byte, [32]byte, error) {
	if s == nil || !c.valid() {
		return nil, [32]byte{}, errors.New("OAuth retention coordinate unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best OAuthBundle
	take := func(b OAuthBundle) {
		clear(best.Document)
		best = b
		best.Document = append([]byte(nil), b.Document...)
	}
	rows, err := s.readOAuthRows()
	defer clearOAuthRows(rows)
	if err == nil {
		for _, row := range rows.Rows {
			if !sameOAuthSession(c, row.Coordinate) {
				continue
			}
			b, openErr := openOAuthRow(row)
			if openErr != nil {
				err = errors.Join(err, openErr)
				continue
			}
			if b.Sequence >= best.Sequence {
				take(b)
			}
			clear(b.Document)
		}
	}
	var pending *oauthPending
	for _, p := range s.pending {
		if sameOAuthSession(c, p.bundle.Coordinate) && (pending == nil || p.bundle.Sequence >= pending.bundle.Sequence) {
			pending = p
		}
	}
	if pending != nil {
		take(pending.bundle)
		return best.Document, best.Baseline, nil
	}
	if err != nil || len(best.Document) == 0 {
		clear(best.Document)
		return nil, [32]byte{}, err
	}
	return best.Document, best.Baseline, nil
}
