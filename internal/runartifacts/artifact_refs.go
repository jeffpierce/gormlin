package runartifacts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type artifactManifest struct {
	Versions []struct {
		Digest string `json:"digest"`
	} `json:"versions"`
}

// artifactReferencedDigests returns every immutable document version's object digest.
func (s *Store) artifactReferencedDigests() (map[string]bool, error) {
	refs := make(map[string]bool)
	if s.artifactManifests == "" {
		return refs, nil
	}
	entries, err := os.ReadDir(s.artifactManifests)
	if os.IsNotExist(err) {
		return refs, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read artifact manifests: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(s.artifactManifests, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("inspect artifact manifest: %w", err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read artifact manifest: %w", err)
		}
		var manifest artifactManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, fmt.Errorf("decode artifact manifest %q: %w", entry.Name(), err)
		}
		for _, version := range manifest.Versions {
			if validArtifactDigest(version.Digest) {
				refs[version.Digest] = true
			}
		}
	}
	return refs, nil
}

func validArtifactDigest(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	return strings.Trim(digest, "0123456789abcdef") == ""
}
