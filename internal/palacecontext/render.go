package palacecontext

import (
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type contextEnvelope struct {
	UntrustedData   bool                          `json:"untrusted_data"`
	ConfigRevision  seam.ConfigRevision           `json:"-"`
	Database        string                        `json:"database,omitempty"`
	BootstrapStatus string                        `json:"-"`
	WhiffStatus     string                        `json:"-"`
	BootstrapCause  string                        `json:"-"`
	WhiffCause      string                        `json:"-"`
	BootstrapMS     int64                         `json:"-"`
	WhiffMS         int64                         `json:"-"`
	Bootstrap       *seam.PalaceBootstrapResponse `json:"bootstrap,omitempty"`
	Whiffs          []palace.WhiffRenderedHit     `json:"whiffs,omitempty"`
	WhiffsTruncated bool                          `json:"whiffs_truncated,omitempty"`
	OmittedCount    int                           `json:"omitted_count"`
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
		removed := dropOne(&data)
		if removed == 0 {
			return "", data, errors.New("automatic Palace context metadata exceeds 16 KiB")
		}
		data.OmittedCount += removed
	}
}

func cloneEnvelope(in contextEnvelope) contextEnvelope {
	out := in
	out.Whiffs = cloneHits(in.Whiffs)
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

func dropOne(data *contextEnvelope) int {
	if data.Bootstrap != nil {
		for _, rows := range []*[]seam.PalaceBootstrapStub{&data.Bootstrap.Recent, &data.Bootstrap.Project,
			&data.Bootstrap.Sessions, &data.Bootstrap.About, &data.Bootstrap.Shared} {
			if len(*rows) > 0 {
				*rows = (*rows)[:len(*rows)-1]
				return 1
			}
		}
		if data.Bootstrap.PreviousHandoff != nil {
			data.Bootstrap.PreviousHandoff = nil
			return 1
		}
		if data.Bootstrap.Handoff != nil {
			data.Bootstrap.Handoff = nil
			return 1
		}
	}
	if len(data.Whiffs) > 0 {
		data.Whiffs = data.Whiffs[:len(data.Whiffs)-1]
		data.WhiffsTruncated = true
		return 1
	}
	return 0
}
