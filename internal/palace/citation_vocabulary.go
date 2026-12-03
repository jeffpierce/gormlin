package palace

import (
	"context"
	"strings"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Citation recognition uses only names visible to this call. The same exact,
// sorted vocabulary is part of the page cursor identity, so two callers with
// equal source scopes cannot reuse each other's broader recognition results.
func (p *citationProjection) citationVisibleVocabulary(ctx context.Context) ([]string, *citationLease, error) {
	bounded, ok := p.source.(interface {
		CitationCatalogFootprint(context.Context) (int, int, error)
		CitationCatalogNamesBounded(context.Context, int, int) ([]string, error)
	})
	if !ok {
		return nil, nil, projectionUnavailable("Bounded Palace catalog names are unavailable for citations.", CauseProjectionUnavailable)
	}
	var names []string
	var lease *citationLease
	var entries, bytes int
	for {
		var err error
		entries, bytes, err = bounded.CitationCatalogFootprint(ctx)
		if err != nil {
			return nil, nil, err
		}
		lease = p.newCitationLease()
		if err := lease.reserve(ctx, entries, bytes); err != nil {
			lease.release()
			return nil, nil, err
		}
		names, err = bounded.CitationCatalogNamesBounded(ctx, entries, bytes)
		if err == nil {
			break
		}
		lease.release()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errorCause(err) != CauseProjectionBoundExceeded {
			return nil, nil, err
		}
		newEntries, newBytes, measureErr := bounded.CitationCatalogFootprint(ctx)
		if measureErr != nil {
			return nil, nil, measureErr
		}
		if newEntries == entries && newBytes == bytes {
			return nil, nil, err
		}
	}

	if cap(names) > entries {
		lease.release()
		return nil, nil, citationBoundExceeded()
	}
	used := cap(names) * (int(unsafe.Sizeof("")) + 32)
	for _, name := range names {
		if len(name) > bytes-used {
			lease.release()
			return nil, nil, citationBoundExceeded()
		}
		used += len(name)
	}
	if len(names) > entries || used > bytes {
		lease.release()
		return nil, nil, citationBoundExceeded()
	}
	lease.unreserve(entries-len(names), bytes-used)
	// Compact in-place so the bounded backing array is the only array held.
	n := 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			lease.release()
			return nil, nil, err
		}
		if seam.PalaceVisible(ctx, name) {
			if strings.Contains(name, ":") {
				lease.release()
				return nil, nil, projectionUnavailable("The Palace citation catalog contains an unsupported database name.", CauseProjectionUnavailable)
			}
			names[n] = name
			n++
		}
	}
	clear(names[n:])
	names = names[:n]
	for i := 1; i < len(names); i++ {
		if i&255 == 0 {
			if err := ctx.Err(); err != nil {
				lease.release()
				return nil, nil, err
			}
		}
		if names[i] < names[i-1] {
			lease.release()
			return nil, nil, projectionUnavailable("The bounded Palace catalog snapshot is not sorted.", CauseProjectionUnavailable)
		}
	}
	if err := ctx.Err(); err != nil {
		lease.release()
		return nil, nil, err
	}
	return names, lease, nil
}
