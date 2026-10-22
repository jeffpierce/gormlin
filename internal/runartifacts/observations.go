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
// or review manifests. Git and filesystem work runs after the ledger snapshot
// closes; it never enumerates a checkout.
func (s *Store) observeRunPaths(ctx context.Context, endpoint seam.SurfaceEndpoint, run seam.OpaqueID) (map[string]pathObservation, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	if s.endpoints != nil {
		if err = s.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
			tx.Close()
			return nil, err
		}
	}
	var owner string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM dag_runs WHERE run_id=?`, string(run)).Scan(&owner); err != nil {
		tx.Close()
		return nil, err
	}
	if owner != string(endpoint.PrincipalID) {
		tx.Close()
		return nil, artifactError("query_principal", "The selected run belongs to another principal.")
	}
	paths := map[string]pathIdentity{}
	rows, err := tx.Query(ctx, `SELECT DISTINCT repository,path FROM run_artifact_file_versions v JOIN run_artifact_publications p ON p.publication_id=v.publication_id WHERE p.principal_id=? AND p.run_id=? AND v.location_intent='workspace'`, owner, string(run))
	if err != nil {
		tx.Close()
		return nil, err
	}
	for rows.Next() {
		var repo, path string
		if err = rows.Scan(&repo, &path); err != nil {
			rows.Close()
			tx.Close()
			return nil, err
		}
		paths[canonicalLocationID(repo, "workspace", path)+"\x00"+path] = pathIdentity{repo, path}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		tx.Close()
		return nil, err
	}
	rows.Close()
	proposals, err := tx.Query(ctx, `SELECT snapshot_json FROM review_proposals WHERE principal_id=? AND run_id=?`, owner, string(run))
	if err != nil {
		tx.Close()
		return nil, err
	}
	for proposals.Next() {
		var raw string
		if err = proposals.Scan(&raw); err != nil {
			proposals.Close()
			tx.Close()
			return nil, err
		}
		addProposalPaths(paths, raw)
	}
	if err = proposals.Err(); err != nil {
		proposals.Close()
		tx.Close()
		return nil, err
	}
	proposals.Close()
	_ = tx.Close()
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
