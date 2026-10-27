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
func (s *Store) observeRunPaths(ctx context.Context, endpoint seam.SurfaceEndpoint, run seam.OpaqueID) (map[string]pathObservation, error) {
	if s.endpoints != nil {
		if err := s.endpoints.ValidateEndpointReadTx(ctx, nil, endpoint); err != nil {
			return nil, err
		}
	}
	run_, err := s.sources.ReadRun(ctx, run)
	if err != nil {
		return nil, err
	}
	owner := run_.Principal
	if owner != string(endpoint.PrincipalID) {
		return nil, artifactError("query_principal", "The selected run belongs to another principal.")
	}
	paths := map[string]pathIdentity{}
	for _, v := range s.mem.publishedPaths(seam.OpaqueID(owner), run) {
		paths[canonicalLocationID(v.Repository, "workspace", v.Path)+"\x00"+v.Path] = pathIdentity{v.Repository, v.Path}
	}
	proposals, err := s.sources.ReviewProposals(ctx, owner, run)
	if err != nil {
		return nil, err
	}
	for _, proposal := range proposals {
		addProposalPaths(paths, proposal.SnapshotJSON)
	}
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
	return out, nil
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
