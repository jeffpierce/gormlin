package review

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type RunRepositorySnapshot struct {
	LocationID string                     `json:"location_id"`
	Snapshot   Snapshot                   `json:"snapshot"`
	Files      []seam.RunReviewFileSource `json:"files"`
}

type RunSetSnapshot struct {
	Source       seam.RunReviewSetSource `json:"source"`
	Repositories []RunRepositorySnapshot `json:"repositories"`
	Digest       string                  `json:"digest"`
}

func captureRunSet(ctx context.Context, source seam.RunReviewSetSource) (RunSetSnapshot, error) {
	set := RunSetSnapshot{Source: source}
	seenRoots := map[string]bool{}
	totalBytes := 0
	for _, repository := range source.Repositories {
		root, err := repositoryRoot(ctx, repository.Repository)
		if err != nil {
			return set, err
		}
		if seenRoots[pathIdentity(root)] {
			return set, errors.New("review: source set gives one repository conflicting location identities")
		}
		seenRoots[pathIdentity(root)] = true
		files, err := mergeRunFiles(root, repository.Files)
		if err != nil {
			return set, err
		}
		paths := make([]string, 0, len(files))
		for _, file := range files {
			paths = append(paths, file.Path)
		}
		snapshot, err := captureManifest(ctx, root, paths, "run_review_set")
		if err != nil {
			return set, err
		}
		for _, file := range snapshot.Files {
			totalBytes += len(file.Before.Content) + len(file.After.Content) + len(file.Index.Content)
		}
		if totalBytes > MaxSnapshotBytes {
			return set, errors.New("review: complete run review snapshot exceeds content bound")
		}
		set.Repositories = append(set.Repositories, RunRepositorySnapshot{LocationID: repository.LocationID, Snapshot: snapshot, Files: files})
	}
	sort.Slice(set.Repositories, func(i, j int) bool { return set.Repositories[i].LocationID < set.Repositories[j].LocationID })
	for _, repository := range set.Repositories {
		if err := repository.Snapshot.CheckCurrent(ctx); err != nil {
			return set, err
		}
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return set, err
	}
	set.Digest = digest(raw)
	return set, set.Verify()
}

func mergeRunFiles(root string, input []seam.RunReviewFileSource) ([]seam.RunReviewFileSource, error) {
	files := map[string]seam.RunReviewFileSource{}
	for _, file := range input {
		path, err := literalPath(root, file.Path)
		if err != nil {
			return nil, err
		}
		key := pathIdentity(path)
		current, found := files[key]
		if !found {
			current = file
			current.Path, current.Sources = path, nil
		}
		for _, source := range file.Sources {
			raw, _ := json.Marshal(source)
			found := false
			for _, prior := range current.Sources {
				before, _ := json.Marshal(prior)
				found = found || string(before) == string(raw)
			}
			if !found {
				current.Sources = append(current.Sources, source)
			}
		}
		files[key] = current
	}
	out := make([]seam.RunReviewFileSource, 0, len(files))
	for _, file := range files {
		out = append(out, file)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (s RunSetSnapshot) Verify() error {
	if s.Digest == "" || len(s.Repositories) != len(s.Source.Repositories) || len(s.Repositories) == 0 {
		return errors.New("review: incomplete run review snapshot")
	}
	expected := s.Digest
	s.Digest = ""
	raw, err := json.Marshal(s)
	if err != nil || digest(raw) != expected {
		return errors.New("review: run review digest mismatch")
	}
	for _, repository := range s.Repositories {
		if err := repository.Snapshot.Verify(); err != nil {
			return err
		}
		if len(repository.Files) != len(repository.Snapshot.Files) {
			return errors.New("review: captured file membership differs from retained source set")
		}
		for i, file := range repository.Snapshot.Files {
			if repository.Files[i].Path != file.Path || len(repository.Files[i].Sources) == 0 {
				return errors.New("review: captured file has no exact retained source membership")
			}
		}
	}
	return nil
}

func (p Proposal) reviewDigest() string {
	if p.RunSet != nil {
		return p.RunSet.Digest
	}
	return p.Snapshot.Digest
}

func (p Proposal) singleRepository() error {
	if p.RunSet != nil && len(p.RunSet.Repositories) != 1 {
		return errors.New("review: this single-repository engine requires one exact member of the whole-run action")
	}
	return nil
}
