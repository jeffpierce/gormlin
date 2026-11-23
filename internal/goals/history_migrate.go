package goals

import "github.com/jeffpierce/gormlin/internal/seam"

// migrationInfo is what moving an older goal file's inline history to the sidecar did to the attribution repairs.
type migrationInfo struct {
	// dropped is the 'attributed' repair records not carried over: each was a ~1 KB copy (candidate, source, target)
	// of a usage membership. folded is how many of them added their origin and source operation to the membership
	// they describe, which is the part of them that decides a later correction (attribution_recovery_correction.go).
	dropped, folded int
}

// foldLegacyRepairs removes the 'attributed' repairs from an older goal's history. An attributed attempt's fact is
// its membership; the repair only said which child origin and which source operation attributed it, so that is
// written onto the membership, the first claim for an attempt winning (a repair whose attempt has no membership is
// dropped with nothing to fold). Most of them re-observed a membership that was attributed while the child ran (the
// repair's time is a later boot's, not the membership's), which is why nothing but the attempt id ties them. Every
// other disposition (incomplete, conflict, no_usage_attempts, source_verified, superseded) is kept as it was.
func foldLegacyRepairs(h *goalHistory) migrationInfo {
	var info migrationInfo
	byAttempt := make(map[seam.OpaqueID]int, len(h.Memberships))
	for i, m := range h.Memberships {
		byAttempt[m.AttemptID] = i
	}
	kept := h.Repairs[:0:0]
	for _, r := range h.Repairs {
		if r.Disposition != "attributed" {
			kept = append(kept, r)
			continue
		}
		info.dropped++
		i, ok := byAttempt[r.AttemptID]
		if !ok || r.AttemptID == "" {
			continue
		}
		m := &h.Memberships[i]
		if m.OriginID == "" {
			m.OriginID, m.SourceOperationID = r.Candidate.WorkOriginID, r.Source.OperationID
			info.folded++
		}
	}
	h.Repairs = kept
	return info
}
