package joblifecycle

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type archivedCursor struct {
	Epoch     string        `json:"e"`
	Revision  uint64        `json:"r"`
	Owners    uint64        `json:"o"`
	Principal seam.OpaqueID `json:"p"`
	Before    time.Time     `json:"t"`
	ID        string        `json:"i"`
	Month     string        `json:"m,omitempty"`
}

// archivedCandidate is one row's place in the Archived view's order: newest month first (the month it is filed
// under, jobfiles.JobArchiveMonth), then the most recently active (At: its UpdatedAt, else CreatedAt), then by id.
type archivedCandidate struct {
	ID        string
	CreatedAt time.Time
	At        time.Time
	Month     string
}

func archivedCandidateOf(job jobfiles.Job, month string) archivedCandidate {
	at := job.UpdatedAt
	if at.IsZero() {
		at = job.CreatedAt
	}
	return archivedCandidate{ID: job.ID, CreatedAt: job.CreatedAt, At: at, Month: month}
}

// first reports whether a comes before b in the view.
func (a archivedCandidate) first(b archivedCandidate) bool {
	switch {
	case a.Month != b.Month:
		return a.Month > b.Month
	case !a.At.Equal(b.At):
		return a.At.After(b.At)
	}
	return a.ID > b.ID
}

func (s *Service) archiveCursorEncode(c archivedCursor) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, s.archiveCursorKey)
	_, _ = mac.Write(raw)
	encoded := base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if len(encoded) > 2048 {
		return "", fmt.Errorf("archive cursor identity exceeds its bound")
	}
	return encoded, nil
}

func (s *Service) archiveCursorDecode(raw string) (archivedCursor, error) {
	var c archivedCursor
	bad := fmt.Errorf("archive cursor is invalid or expired")
	if len(raw) > 2048 {
		return c, bad
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 2 {
		return c, bad
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return c, bad
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return c, bad
	}
	mac := hmac.New(sha256.New, s.archiveCursorKey)
	_, _ = mac.Write(body)
	if !hmac.Equal(signature, mac.Sum(nil)) || json.Unmarshal(body, &c) != nil || c.Principal == "" || c.Epoch == "" || c.ID == "" || !jobfiles.IsArchiveMonth(c.Month) {
		return archivedCursor{}, bad
	}
	return c, nil
}

// ListArchivedPage filters by retained kind owner before counting or cutting a
// page. Unattributable records are never shown or assigned to a principal.
func (s *Service) ListArchivedPage(ctx context.Context, principal seam.OpaqueID, q seam.ArchivedJobPageRequest) (seam.ArchivedJobPage, error) {
	var out seam.ArchivedJobPage
	if s == nil || s.jobs == nil || principal == "" || len(principal) > 512 || !utf8.ValidString(string(principal)) {
		return out, fmt.Errorf("archive requires an exact principal")
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Limit < 1 || q.Limit > 100 {
		return out, fmt.Errorf("archive page size must be 1 to 100")
	}
	var cursor archivedCursor
	var err error
	if q.Cursor != "" {
		cursor, err = s.archiveCursorDecode(q.Cursor)
		if err != nil {
			s.log.Info("jobs archive restarted from the first page", "module", "jobs", "cause", err.Error())
			out.CursorReset = true
			q.Cursor = ""
		} else if cursor.Principal != principal {
			return out, fmt.Errorf("archive cursor belongs to another principal")
		} else if stamp := s.jobs.ArchiveStamp(); cursor.Epoch != stamp.Epoch || cursor.Revision != stamp.Revision {
			return out, jobfiles.ErrArchiveChanged
		}
	}
	s.mu.Lock()
	releaseOwners := s.holdSnapshotKindsLocked()
	defer releaseOwners()
	owners := make(map[string]Syncer, len(s.syncers))
	for kind, owner := range s.syncers {
		if r := s.ownedKinds[kind]; r != nil && (r.closing || r.closingIntent.Load()) {
			continue
		}
		owners[kind] = owner
	}
	readers := make(map[string]func(jobfiles.Job) (seam.OpaqueID, error), len(s.archivePrincipals))
	for kind, read := range s.archivePrincipals {
		if r := s.ownedKinds[kind]; r != nil && (r.closing || r.closingIntent.Load()) {
			continue
		}
		readers[kind] = read
	}
	ownerRevision := s.archiveOwnerRevision
	s.mu.Unlock()
	if q.Cursor != "" && cursor.Owners != ownerRevision {
		return out, jobfiles.ErrArchiveChanged
	}
	out.Jobs, out.TotalExact = []seam.ArchivedJob{}, true
	var selected []archivedCandidate
	stamp, err := s.jobs.ScanArchived(ctx, func(job jobfiles.Job, month string, itemErr error) error {
		if itemErr != nil {
			out.TotalExact = false
			return nil
		}
		read := readers[job.Kind]
		if read == nil {
			out.TotalExact = false
			return nil
		}
		owner, readErr := read(job)
		if readErr != nil || owner == "" || len(owner) > 512 || !utf8.ValidString(string(owner)) {
			out.TotalExact = false
			return nil
		}
		if owner != principal {
			return nil
		}
		out.Total++
		candidate := archivedCandidateOf(job, month)
		if q.Cursor != "" && !(archivedCandidate{ID: cursor.ID, At: cursor.Before, Month: cursor.Month}).first(candidate) {
			return nil
		}
		selected = append(selected, candidate)
		sort.Slice(selected, func(i, j int) bool { return selected[i].first(selected[j]) })
		if len(selected) > q.Limit+1 {
			selected = selected[:q.Limit+1]
		}
		return nil
	})
	if err != nil {
		return seam.ArchivedJobPage{}, err
	}
	if q.Cursor != "" && (cursor.Epoch != stamp.Epoch || cursor.Revision != stamp.Revision) {
		return seam.ArchivedJobPage{}, jobfiles.ErrArchiveChanged
	}
	out.HasMore = len(selected) > q.Limit
	if out.HasMore {
		selected = selected[:q.Limit]
	}
	reviewCtx, cancelReviews := context.WithTimeout(ctx, 3*time.Second)
	defer cancelReviews()
	for _, item := range selected {
		if err := ctx.Err(); err != nil {
			return seam.ArchivedJobPage{}, err
		}
		job, placement, readErr := s.jobs.ReadArchived(ctx, item.ID)
		if jobfiles.IsMissing(readErr) || errors.Is(readErr, jobfiles.ErrNotArchived) {
			out.Total--
			s.log.Info("archived job left out of page", "module", "jobs", "job_id", item.ID, "month", item.Month, "cause", readErr)
			continue
		}
		if readErr != nil || placement.Month != item.Month || !job.CreatedAt.Equal(item.CreatedAt) {
			return seam.ArchivedJobPage{}, jobfiles.ErrArchiveChanged
		}
		read := readers[job.Kind]
		if read == nil {
			return seam.ArchivedJobPage{}, jobfiles.ErrArchiveChanged
		}
		owner, readErr := read(job)
		if readErr != nil || owner != principal {
			return seam.ArchivedJobPage{}, jobfiles.ErrArchiveChanged
		}
		row := seam.ArchivedJob{ID: job.ID, Kind: job.Kind, Title: job.Title, State: job.State, Cause: job.Cause, CreatedAt: job.CreatedAt, UpdatedAt: job.UpdatedAt,
			OwnerConversationID: job.Owner.ConversationID, Month: item.Month}
		if at := placement.ArchivedAt; !at.IsZero() {
			row.ArchivedAt = &at // a job archived before the stamp existed has no archive time
		}
		if reviewer, ok := owners[job.Kind].(ArchivedDeliveryReviewer); ok {
			review, reviewErr := reviewer.ArchivedJobDeliveryReview(reviewCtx, job)
			if reviewErr != nil {
				review = "Result delivery could not be verified. Inspect the parent conversation before sending it again."
				if job.Kind == "child" {
					row.OwnerConversationID = ""
				}
			}
			row.DeliveryReview = review
		} else if job.Kind == "child" {
			row.DeliveryReview = "Child result delivery could not be verified. Inspect the parent conversation before sending it again."
			row.OwnerConversationID = ""
		}
		out.Jobs = append(out.Jobs, row)
	}
	if out.HasMore && len(selected) > 0 {
		last := selected[len(selected)-1]
		out.NextCursor, err = s.archiveCursorEncode(archivedCursor{Epoch: stamp.Epoch, Revision: stamp.Revision, Owners: ownerRevision, Principal: principal, Before: last.At, ID: last.ID, Month: last.Month})
		if err != nil {
			return seam.ArchivedJobPage{}, err
		}
	}
	orphans, total, err := s.jobs.ListOrphanSidecars(MaxArchivedShown)
	if err != nil {
		return seam.ArchivedJobPage{}, err
	}
	out.OrphanSidecars = make([]seam.OrphanJobSidecars, 0, len(orphans))
	out.OrphanTotal = total
	for _, orphan := range orphans {
		out.OrphanSidecars = append(out.OrphanSidecars, seam.OrphanJobSidecars{ID: orphan.ID, Paths: orphan.Paths})
	}
	if err := ctx.Err(); err != nil {
		return seam.ArchivedJobPage{}, err
	}
	if s.jobs.ArchiveStamp() != stamp {
		return seam.ArchivedJobPage{}, jobfiles.ErrArchiveChanged
	}
	s.mu.Lock()
	ownersChanged := s.archiveOwnerRevision != ownerRevision
	s.mu.Unlock()
	if ownersChanged {
		return seam.ArchivedJobPage{}, jobfiles.ErrArchiveChanged
	}
	return out, nil
}
