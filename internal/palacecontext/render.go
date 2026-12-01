package palacecontext

import (
	"encoding/json"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type contextEnvelope struct {
	UntrustedData   bool                          `json:"untrusted_data"`
	ConfigRevision  seam.ConfigRevision           `json:"-"`
	Database        string                        `json:"database,omitempty"`
	BootstrapStatus string                        `json:"bootstrap_status,omitempty"`
	WhiffStatus     string                        `json:"whiff_status,omitempty"`
	BootstrapCause  string                        `json:"bootstrap_cause,omitempty"`
	PersonalStatus  string                        `json:"personal_database_status,omitempty"`
	PersonalCause   string                        `json:"personal_database_cause,omitempty"`
	WhiffCause      string                        `json:"whiff_cause,omitempty"`
	BootstrapMS     int64                         `json:"-"`
	WhiffMS         int64                         `json:"-"`
	Bootstrap       *seam.PalaceBootstrapResponse `json:"bootstrap,omitempty"`
	Whiffs          modelWhiffHits                `json:"whiffs,omitempty"`
	WhiffsTruncated bool                          `json:"whiffs_truncated,omitempty"`
	OmittedCount    int                           `json:"omitted_count"`
	// cuts names every record boundedJSON dropped to fit the bound, in the
	// order it dropped them (envelope_cuts.go logs them).
	cuts []string
}

// modelWhiffHits preserves admission order for bounding and habituation. Only
// the rendered copy is arm-ordered, and diagnostic scores never reach a model.
type modelWhiffHits []palace.WhiffRenderedHit

func (hits modelWhiffHits) MarshalJSON() ([]byte, error) {
	type hit struct {
		Database      string
		MemoryID      int64
		Subject       string
		Snippet       string
		Arm           palace.WhiffArm
		MatchedFields []string
	}
	ordered := palace.OrderWhiffHits(hits)
	out := make([]hit, 0, len(ordered))
	for _, item := range ordered {
		out = append(out, hit{Database: item.Database, MemoryID: item.MemoryID, Subject: item.Subject,
			Snippet: item.Snippet, Arm: item.Arm, MatchedFields: item.MatchedFields})
	}
	return json.Marshal(out)
}

func cloneHits(hits []palace.WhiffRenderedHit) []palace.WhiffRenderedHit {
	out := append([]palace.WhiffRenderedHit(nil), hits...)
	for i := range out {
		out[i].MatchedFields = append([]string(nil), hits[i].MatchedFields...)
	}
	return out
}

// boundedJSON drops complete records only. The contract's 16 KiB bound is on
// the whole UTF-8 JSON value; bodies, subjects and provenance are never sliced.
func boundedJSON(data contextEnvelope) (string, contextEnvelope, error) {
	data = cloneEnvelope(data)
	for {
		raw, err := json.Marshal(data)
		if err != nil {
			return "", data, err
		}
		if len(raw) <= maxContextJSONBytes {
			return string(raw), data, nil
		}
		cut := dropOne(&data)
		if cut == "" {
			return "", data, errors.New("automatic Palace context metadata exceeds 16 KiB")
		}
		data.cuts = append(data.cuts, cut)
		data.OmittedCount++
	}
}

func cloneEnvelope(in contextEnvelope) contextEnvelope {
	out := in
	out.Whiffs = cloneHits(in.Whiffs)
	out.cuts = append([]string(nil), in.cuts...)
	if in.Bootstrap != nil {
		copy := *in.Bootstrap
		copy.Roles = append([]seam.PalaceBootstrapRoleStatus(nil), in.Bootstrap.Roles...)
		copy.Recent = append([]seam.PalaceBootstrapStub(nil), in.Bootstrap.Recent...)
		copy.Sessions = append([]seam.PalaceBootstrapStub(nil), in.Bootstrap.Sessions...)
		copy.Project = append([]seam.PalaceBootstrapStub(nil), in.Bootstrap.Project...)
		copy.Shared = append([]seam.PalaceBootstrapStub(nil), in.Bootstrap.Shared...)
		copy.About = append([]seam.PalaceBootstrapStub(nil), in.Bootstrap.About...)
		if in.Bootstrap.Handoff != nil {
			handoff := *in.Bootstrap.Handoff
			copy.Handoff = &handoff
		}
		if in.Bootstrap.PreviousHandoff != nil {
			previous := *in.Bootstrap.PreviousHandoff
			copy.PreviousHandoff = &previous
		}
		out.Bootstrap = &copy
	}
	return out
}

// dropOne removes the least important record and names it. Whiffs go first,
// lowest-admitted first: a session's orientation (stubs, then the previous
// handoff, then the handoff itself) never loses to a whiff (w2rank_review2 R1:
// twelve whiffs pushed the prime handoff and all six stubs out of a bootstrap
// turn). It returns "" when nothing is left to drop.
func dropOne(data *contextEnvelope) string {
	if n := len(data.Whiffs); n > 0 {
		last := data.Whiffs[n-1]
		data.Whiffs = data.Whiffs[:n-1]
		data.WhiffsTruncated = true
		return cutWhiff + ":" + last.Database + ":" + strconv.FormatInt(last.MemoryID, 10)
	}
	boot := data.Bootstrap
	if boot == nil {
		return ""
	}
	for _, arm := range []struct {
		name, database string
		rows           *[]seam.PalaceBootstrapStub
	}{{"recent", boot.Scope.Personal, &boot.Recent}, {"project", boot.Scope.Project, &boot.Project},
		{"sessions", boot.Scope.Sessions, &boot.Sessions}, {"about", boot.Scope.About, &boot.About},
		{"shared", boot.Scope.Shared, &boot.Shared}} {
		if n := len(*arm.rows); n > 0 {
			id := (*arm.rows)[n-1].ID
			*arm.rows = (*arm.rows)[:n-1]
			return arm.name + ":" + arm.database + ":" + strconv.FormatInt(id, 10)
		}
	}
	if boot.PreviousHandoff != nil {
		id := boot.PreviousHandoff.ID
		boot.PreviousHandoff = nil
		return cutPreviousHandoff + ":" + boot.Scope.Handoff + ":" + strconv.FormatInt(id, 10)
	}
	if boot.Handoff != nil {
		id := boot.Handoff.ID
		boot.Handoff = nil
		return cutHandoff + ":" + boot.Scope.Handoff + ":" + strconv.FormatInt(id, 10)
	}
	return ""
}
