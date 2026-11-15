package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type pathObservation struct {
	Known, Changed, Exists bool
	Digest                 string
}

// observeRunPaths reads only paths already named by retained run publications
// or review manifests. It never enumerates a checkout.
func (s *Store) observeRunPaths(ctx context.Context, run seam.OpaqueID, owner string, catalog *catalogSnapshot) map[string]pathObservation {
	paths := map[string]pathIdentity{}
	s.readSource(run, "publications", catalog, func() error {
		published, err := s.publishedPaths(ctx, run)
		for _, v := range published {
			paths[canonicalLocationID(v.Repository, "workspace", v.Path)+"\x00"+v.Path] = pathIdentity{v.Repository, v.Path}
		}
		return err
	})
	s.readSource(run, "review", catalog, func() error {
		proposals, err := s.sources.ReviewProposals(ctx, owner, run)
		for _, proposal := range proposals {
			addProposalPaths(paths, proposal.SnapshotJSON)
		}
		return err
	})
	out := make(map[string]pathObservation, len(paths))
	for key, item := range paths {
		changed, observeErr := explicitGitChange(ctx, item.repository, item.path)
		observation := pathObservation{Known: observeErr == nil, Changed: changed}
		if observeErr == nil {
			absolute := filepath.Join(item.repository, filepath.FromSlash(item.path))
			data, _, readErr := readFile(ctx, absolute)
			if readErr == nil {
				observation.Exists = true
				observation.Digest = digest(data)
			} else if errors.Is(readErr, os.ErrNotExist) {
				observation.Exists = false
			} else {
				observation.Known = false
			}
		}
		out[key] = observation
	}
	return out
}

type pathIdentity struct{ repository, path string }

func addProposalPaths(paths map[string]pathIdentity, raw string) {
	var proposal struct {
		Snapshot struct {
			Repository string `json:"repository"`
			Files      []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"snapshot"`
		RunSet *struct {
			Repositories []struct {
				LocationID string `json:"location_id"`
				Snapshot   struct {
					Repository string `json:"repository"`
				} `json:"snapshot"`
				Files []struct {
					Path string `json:"path"`
				} `json:"files"`
			} `json:"repositories"`
		} `json:"run_set"`
	}
	if json.Unmarshal([]byte(raw), &proposal) != nil {
		return
	}
	for _, f := range proposal.Snapshot.Files {
		if proposal.Snapshot.Repository != "" && f.Path != "" {
			paths[canonicalLocationID(proposal.Snapshot.Repository, "workspace", f.Path)+"\x00"+f.Path] = pathIdentity{proposal.Snapshot.Repository, f.Path}
		}
	}
	if proposal.RunSet != nil {
		for _, repo := range proposal.RunSet.Repositories {
			for _, f := range repo.Files {
				if repo.Snapshot.Repository != "" && f.Path != "" {
					paths[canonicalLocationID(repo.Snapshot.Repository, "workspace", f.Path)+"\x00"+f.Path] = pathIdentity{repo.Snapshot.Repository, f.Path}
				}
			}
		}
	}
}
