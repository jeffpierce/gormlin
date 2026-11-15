package runartifacts

import "github.com/jeffpierce/gormlin/internal/seam"

// Rebuildable evidence status is process-local, like the exports themselves.
func (s *Store) setTranscriptIssues(run seam.OpaqueID, issues []seam.RunArtifactIssue) {
	s.transcriptStatusMu.Lock()
	defer s.transcriptStatusMu.Unlock()
	if s.transcriptStatus == nil {
		s.transcriptStatus = make(map[seam.OpaqueID][]seam.RunArtifactIssue)
	}
	s.transcriptStatus[run] = append([]seam.RunArtifactIssue{}, issues...)
}

func (s *Store) transcriptIssues(run seam.OpaqueID) []seam.RunArtifactIssue {
	s.transcriptStatusMu.Lock()
	defer s.transcriptStatusMu.Unlock()
	issues, observed := s.transcriptStatus[run]
	if !observed {
		return []seam.RunArtifactIssue{{Source: "transcripts", Code: "source_read_failed"}}
	}
	return append([]seam.RunArtifactIssue{}, issues...)
}
