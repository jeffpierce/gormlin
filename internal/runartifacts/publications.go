package runartifacts

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// publications reads a run's publication records from the run's job body, the
// one copy of them. A record that does not decode is reported, never skipped.
func (s *Store) publications(ctx context.Context, run seam.OpaqueID) ([]*publicationRecord, error) {
	raws, err := s.sources.Publications(ctx, run)
	if err != nil {
		return nil, err
	}
	out, err := decodePublications(run, raws)
	if err == nil {
		s.log.DebugContext(ctx, "run artifact publications read", "run_id", run, "publications", len(out))
	}
	return out, err
}

func decodePublications(run seam.OpaqueID, raws []json.RawMessage) ([]*publicationRecord, error) {
	out := make([]*publicationRecord, 0, len(raws))
	for i, raw := range raws {
		var p publicationRecord
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("run artifacts: publication %d of run %s is unreadable: %w", i, run, err)
		}
		out = append(out, &p)
	}
	return out, nil
}

// publishedVersions lists the file versions published for a run, oldest
// first, with the publication each belongs to.
func (s *Store) publishedVersions(ctx context.Context, run seam.OpaqueID) ([]publishedVersion, error) {
	pubs, err := s.publications(ctx, run)
	if err != nil {
		return nil, err
	}
	return versionsOf(pubs), nil
}

func versionsOf(pubs []*publicationRecord) []publishedVersion {
	var out []publishedVersion
	for _, p := range pubs {
		for _, v := range p.Versions {
			out = append(out, publishedVersion{Version: v, Publication: p.ID, Task: p.Task, Attempt: p.Attempt})
		}
	}
	return out
}

func (s *Store) publishedVersion(ctx context.Context, run, version seam.OpaqueID) (versionRecord, bool, error) {
	all, err := s.publishedVersions(ctx, run)
	if err != nil {
		return versionRecord{}, false, err
	}
	for _, v := range all {
		if v.Version.ID == version {
			return v.Version, true, nil
		}
	}
	return versionRecord{}, false, nil
}
