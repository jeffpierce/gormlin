package conversation

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// childJobMu serializes read-modify-write of a child's jobs/<origin>.json.
var childJobMu sync.Mutex

// updateChildJobBody rewrites the childOriginRecord body of a child's job file
// through the jobs home writer, leaving the envelope as it is.
func (s *Store) updateChildJobBody(origin seam.OpaqueID, mutate func(*childOriginRecord)) error {
	childJobMu.Lock()
	defer childJobMu.Unlock()
	job, err := s.homes.Jobs.Read(string(origin))
	if err != nil {
		return fmt.Errorf("conversation: reading child job %s: %w", origin, err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		return fmt.Errorf("conversation: decoding child job %s: %w", origin, err)
	}
	mutate(&rec)
	if job.Body, err = json.Marshal(rec); err != nil {
		return fmt.Errorf("conversation: encoding child job %s: %w", origin, err)
	}
	if err = s.homes.Jobs.Write(job); err != nil {
		return fmt.Errorf("conversation: writing child job %s: %w", origin, err)
	}
	return nil
}

// recordChildResultDurable keeps a captured result in the child's job file:
// the one durable copy, from which children() refills the in-process books.
func (s *Store) recordChildResultDurable(obs seam.ChildResultObservation) error {
	return s.updateChildJobBody(obs.ChildWorkOriginID, func(rec *childOriginRecord) {
		for i := range rec.Results {
			if rec.Results[i].ResultID == obs.ResultID {
				rec.Results[i] = obs
				return
			}
		}
		rec.Results = append(rec.Results, obs)
	})
}

// recordChildPublicationDurable keeps a result's publication receipt in the
// child's job file.
func (s *Store) recordChildPublicationDurable(origin seam.OpaqueID, pub seam.ChildResultPublication) error {
	return s.updateChildJobBody(origin, func(rec *childOriginRecord) {
		for i := range rec.Publications {
			if rec.Publications[i].ResultID == pub.ResultID {
				rec.Publications[i] = pub
				return
			}
		}
		rec.Publications = append(rec.Publications, pub)
	})
}

// adoptChildRecords moves the results and publications stored in a job body
// into the in-process books; the origin book keeps only the assignment.
// It returns how many results and publications it adopted.
func (st *childState) adoptChildRecords(rec *childOriginRecord) (results, publications int) {
	for _, obs := range rec.Results {
		st.results[obs.ResultID] = obs
		if obs.ResultSequence > st.resultSeq {
			st.resultSeq = obs.ResultSequence
		}
		results++
	}
	for _, pub := range rec.Publications {
		st.published[pub.ResultID] = pub
		publications++
	}
	rec.Results, rec.Publications = nil, nil
	return results, publications
}
