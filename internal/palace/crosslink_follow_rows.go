package palace

import (
	"context"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CrosslinkFollowRows returns a detached, metadata-free projection input and
// its revision from one store lock. The caller's limits include the row slice
// slots and the string and writer data retained by each row.
func (s *Store) CrosslinkFollowRows(ctx context.Context, maxBytes int64, maxEntries int) ([]CrossDBEdge, uint64, error) {
	if s == nil {
		return nil, 0, projectionUnavailable("The Palace crosslink source is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.crosslinks == nil {
		return []CrossDBEdge{}, 0, nil
	}
	count, used := 0, int64(0)
	for _, edge := range s.crosslinks.edges {
		if err := memoryContext(ctx); err != nil {
			return nil, 0, err
		}
		if edge == nil {
			continue
		}
		charge := crosslinkFollowRowBytes(*edge)
		if maxEntries < 0 || count >= maxEntries || charge < 0 || used > maxBytes || charge > maxBytes-used {
			return nil, 0, projectionError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryExplicitPolicyOnly,
				"The Palace crosslink projection would exceed its retention bound.", CauseProjectionBoundExceeded)
		}
		count++
		used += charge
	}
	rows := make([]CrossDBEdge, 0, count)
	for _, edge := range s.crosslinks.edges {
		if err := memoryContext(ctx); err != nil {
			return nil, 0, err
		}
		if edge == nil {
			continue
		}
		row := *edge
		row.Metadata = nil
		row.SourceDB, row.TargetDB = strings.Clone(row.SourceDB), strings.Clone(row.TargetDB)
		row.RelationType, row.CreatedBy = strings.Clone(row.RelationType), strings.Clone(row.CreatedBy)
		if row.AuthoredBy != nil {
			writer := *row.AuthoredBy
			writer.Kind, writer.Principal = strings.Clone(writer.Kind), strings.Clone(writer.Principal)
			writer.OperationID, writer.UsageAttemptID = strings.Clone(writer.OperationID), strings.Clone(writer.UsageAttemptID)
			writer.Model, writer.Route = strings.Clone(writer.Model), strings.Clone(writer.Route)
			row.AuthoredBy = &writer
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return crosslinkRowLess(rows[i], rows[j]) })
	if err := memoryContext(ctx); err != nil {
		return nil, 0, err
	}
	return rows, s.crosslinks.revision, nil
}
