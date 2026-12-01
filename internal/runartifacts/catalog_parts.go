package runartifacts

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A run's catalog is built from two parts that change for different reasons.
//
// The work part is the repository side: files the run published and files its
// changesets name, each with its state in the working tree. It is built again
// when the run's publication records change, when the review book's change
// count or the jobs home's archive stamp has moved and the run's changesets or
// their actions read differently, when an agent's display name changes, and
// whenever the page asks for a refresh (on opening the view, on window focus,
// on Refresh): the working tree publishes no change of its own.
//
// The evidence part is the retained evidence: transition-log exports, command
// output, transcript exports and Open receipts. It is built again when this
// package's own change count for the run moves (an export, a transcript
// status, a receipt), when the run's log exports read differently, or when the
// jobs home's stamp has moved and the run's command jobs read differently.
//
// Anything else answers from the parts already built, and when neither part
// was built again the reply is the same snapshot.

// jobStamps are the jobs home's in-process change stamps (internal/jobfiles):
// RetainedStamp moves with every job file written, ArchiveStamp with every
// archive move.
type jobStamps interface {
	RetainedStamp() jobfiles.RetainedStamp
	ArchiveStamp() jobfiles.ArchiveStamp
}

type workPart struct {
	version       uint64
	files         []seam.RunArtifactFile
	issues        []seam.RunArtifactIssue
	review        *runReview
	reviewPrint   string
	reviewChanges uint64
	archive       string
	publications  string
	names         map[seam.OpaqueID]string
	counted       bool // the review reader counts changes, so the part can be kept
}

type evidencePart struct {
	version         uint64
	files           []seam.RunArtifactFile
	resources       []seam.RunArtifactResource
	receipts        []seam.RunArtifactsOpenReceipt
	issues          []seam.RunArtifactIssue
	generation      uint64
	logs            string
	jobsStamp       string
	jobsPrint       string
	jobs            []seam.JobRecord
	jobsErr         error
	transcriptPrint string
}

func (s *Store) jobsStamp() string {
	if s.stamps == nil {
		return ""
	}
	stamp := s.stamps.RetainedStamp()
	return fmt.Sprintf("%s:%d", stamp.Epoch, stamp.Revision)
}

func (s *Store) archiveStamp() string {
	if s.stamps == nil {
		return ""
	}
	stamp := s.stamps.ArchiveStamp()
	return fmt.Sprintf("%s:%d", stamp.Epoch, stamp.Revision)
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func publicationsPrint(raws []json.RawMessage, err error) string {
	var b strings.Builder
	b.WriteString(errorText(err))
	for _, raw := range raws {
		b.WriteString("\x00")
		b.Write(raw)
	}
	return digestString(b.String())
}

func logExportsPrint(rows []LogExportRow, err error) string {
	raw, _ := json.Marshal(rows)
	return digestString(errorText(err) + "\x00" + string(raw))
}

// jobsPrint names what the catalog shows of the run's command jobs: each
// job's identity and its output coverage.
func jobsPrint(jobs []seam.JobRecord, err error) string {
	var b strings.Builder
	b.WriteString(errorText(err))
	for _, job := range jobs {
		coverage, _ := json.Marshal(job.Output)
		fmt.Fprintf(&b, "\x00%s:%s:%s", job.JobID, job.JobAttemptID, coverage)
	}
	return digestString(b.String())
}

func sameNames(a, b map[seam.OpaqueID]string) bool {
	if len(a) != len(b) {
		return false
	}
	for id, name := range a {
		if other, ok := b[id]; !ok || other != name {
			return false
		}
	}
	return true
}
