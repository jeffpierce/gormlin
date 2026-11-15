package palace

import (
	"context"
	"strings"
	"unsafe"
)

// CitationCatalogFootprint measures the bounded catalog snapshot without
// allocating it. CitationCatalogNamesBounded rechecks under its own lock.
func (s *Store) CitationCatalogFootprint(ctx context.Context) (int, int, error) {
	if s == nil {
		return 0, 0, projectionUnavailable("The Palace catalog is unavailable.", CauseProjectionUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	count, slotBytes := len(s.catalog), int(unsafe.Sizeof(""))+32
	if count > ProjectionMaxEntries || count > ProjectionMaxRetainedBytes/slotBytes {
		return 0, 0, citationBoundExceeded()
	}
	bytes := count * slotBytes
	for name := range s.catalog {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		if len(name) > ProjectionMaxRetainedBytes-bytes {
			return 0, 0, citationBoundExceeded()
		}
		bytes += len(name)
	}
	return count, bytes, nil
}

// CitationCatalogNamesBounded returns an owned, sorted snapshot without loading
// databases. It checks the entire catalog before allocating and respects the
// caller's already-reserved limits. Visibility filtering belongs to the caller.
func (s *Store) CitationCatalogNamesBounded(ctx context.Context, maxEntries, maxBytes int) ([]string, error) {
	if s == nil {
		return nil, projectionUnavailable("The Palace catalog is unavailable.", CauseProjectionUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	count, bytes := len(s.catalog), 0
	if maxEntries < 0 || maxBytes < 0 || count > maxEntries {
		s.mu.RUnlock()
		return nil, citationBoundExceeded()
	}
	slotBytes := int(unsafe.Sizeof("")) + 32
	if count > maxBytes/slotBytes {
		s.mu.RUnlock()
		return nil, citationBoundExceeded()
	}
	bytes = count * slotBytes
	for name := range s.catalog {
		if err := ctx.Err(); err != nil {
			s.mu.RUnlock()
			return nil, err
		}
		if len(name) > maxBytes-bytes {
			s.mu.RUnlock()
			return nil, citationBoundExceeded()
		}
		bytes += len(name)
	}
	names := make([]string, 0, count)
	for name := range s.catalog {
		if err := ctx.Err(); err != nil {
			s.mu.RUnlock()
			return nil, err
		}
		names = append(names, strings.Clone(name))
	}
	s.mu.RUnlock()
	if err := sortCitationNames(ctx, names); err != nil {
		return nil, err
	}
	return names, nil
}

// sortCitationNames uses bounded in-place heapsort and checks cancellation
// during sorting, including unusually large catalogs.
func sortCitationNames(ctx context.Context, names []string) error {
	work := 0
	sift := func(root, end int) error {
		for root*2+1 <= end {
			work++
			if work&255 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			child := root*2 + 1
			if child+1 <= end && names[child] < names[child+1] {
				child++
			}
			if names[root] >= names[child] {
				break
			}
			names[root], names[child] = names[child], names[root]
			root = child
		}
		return nil
	}
	for start := len(names) / 2; start > 0; start-- {
		if err := sift(start-1, len(names)-1); err != nil {
			return err
		}
	}
	for end := len(names) - 1; end > 0; end-- {
		names[0], names[end] = names[end], names[0]
		if err := sift(0, end-1); err != nil {
			return err
		}
	}
	return ctx.Err()
}
