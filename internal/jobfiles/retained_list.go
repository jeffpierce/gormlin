package jobfiles

import "fmt"

// ListRetainedStrict observes active and archived envelopes under one placement
// lock. Unlike the display list it fails on unreadable data: callers using the
// result to enforce durable identity must not mistake a skipped file for absence.
func (s *Store) ListRetainedStrict(kind string) ([]Job, error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	defer finish()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, attempt := range s.uncertainWrites {
		if kind == "" || attempt.job.Kind == kind {
			return nil, ErrWriteUnconfirmed
		}
	}
	var jobs []Job
	seen := make(map[string]struct{})
	for _, folder := range []string{Folder, ArchiveFolder} {
		names, err := s.files.List(folder, ".json")
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			var job Job
			if err := s.files.ReadJSON(folder+"/"+name, &job); err != nil {
				return nil, fmt.Errorf("jobfiles: retained envelope %s/%s unreadable: %w", folder, name, err)
			}
			if !validID.MatchString(job.ID) || name != job.ID+".json" || job.Kind == "" {
				return nil, fmt.Errorf("jobfiles: retained envelope %s/%s has invalid identity", folder, name)
			}
			if _, exists := seen[job.ID]; exists {
				return nil, fmt.Errorf("jobfiles: duplicate retained envelope for %s", job.ID)
			}
			seen[job.ID] = struct{}{}
			if kind == "" || job.Kind == kind {
				jobs = append(jobs, job)
			}
		}
	}
	sortJobs(jobs)
	return jobs, nil
}
