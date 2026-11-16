package runartifacts

import (
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rebuildable evidence status is process-local, like the exports themselves.
// A run's status changes only when a capture settles with a different result,
// so a capture that finds what the last one found changes nothing a reader sees.
func (s *Store) setTranscriptIssues(run seam.OpaqueID, issues []seam.RunArtifactIssue) {
	s.transcriptStatusMu.Lock()
	if s.transcriptStatus == nil {
		s.transcriptStatus = make(map[seam.OpaqueID][]seam.RunArtifactIssue)
	}
	prior, observed := s.transcriptStatus[run]
	next := append([]seam.RunArtifactIssue{}, issues...)
	s.transcriptStatus[run] = next
	s.transcriptStatusMu.Unlock()
	if !observed || !reflect.DeepEqual(prior, next) {
		s.evidenceChanged(run)
	}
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
