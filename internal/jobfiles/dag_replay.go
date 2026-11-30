package jobfiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"
)

// DAGReplayKind is an internal retained command fact, not a runnable job.
// Its envelope is kept after run deletion and may contain task instructions.
const DAGReplayKind = "dag_command"

var (
	ErrDAGReplayConflict = errors.New("DAG command identity was already used for a different request")
	// ErrDAGReplayUnconfirmed: the retained command record is unreadable, invalid or not in the phase the call needs.
	ErrDAGReplayUnconfirmed = errors.New("DAG command record is unreadable, invalid or not in the expected phase")
	errReplayPlacedFirst    = errors.New("another caller created this command record first")
	errReplayRetired        = errors.New("this command record was deleted; a stale owner cannot recreate it")
)

// CanonicalRequest must include every original host-stamped identity and
// request field. RunID is retained target metadata; a fresh create retry does
// not compare its newly proposed RunID against the original one.
type DAGReplayRequest struct {
	PrincipalID      string
	CommandID        string
	Operation        string
	RunID            string
	CanonicalRequest []byte
}

type DAGReplayRecord struct {
	Version          int    `json:"version"`
	Generation       uint64 `json:"generation"`
	PrincipalID      string `json:"principal_id"`
	CommandID        string `json:"command_id"`
	Operation        string `json:"operation"`
	RunID            string `json:"run_id,omitempty"`
	CanonicalRequest []byte `json:"canonical_request"`
	Phase            string `json:"phase"`
	CanonicalResult  []byte `json:"canonical_result,omitempty"`
	ReservedBytes    int64  `json:"reserved_bytes"`
}

type DAGReplayBegin struct {
	Job       Job
	Record    DAGReplayRecord
	Attempted bool
	Created   bool
}

type DAGReplayResult struct {
	CanonicalResult []byte
	Refused         bool
}

type DAGReplayCompletion struct {
	Attempted Job
	Committed bool
}

func dagReplayID(principal, command string) string {
	key, _ := json.Marshal([2]string{principal, command})
	sum := sha256.Sum256(key)
	return "drc_" + hex.EncodeToString(sum[:])
}

func validateDAGReplayIdentity(r DAGReplayRequest) error {
	for _, v := range []string{r.PrincipalID, r.CommandID, r.Operation, r.RunID} {
		if len(v) > 512 || !utf8.ValidString(v) {
			return errors.New("DAG replay identity is invalid")
		}
	}
	if r.PrincipalID == "" || r.CommandID == "" || len(r.Operation) > 64 {
		return errors.New("DAG replay identity is incomplete")
	}
	if len(r.CanonicalRequest) == 0 || len(r.CanonicalRequest) > 1<<20 || !json.Valid(r.CanonicalRequest) {
		return errors.New("DAG replay request exceeds its canonical bounds")
	}
	return nil
}

func validateDAGReplayRequest(r DAGReplayRequest) error {
	if err := validateDAGReplayIdentity(r); err != nil {
		return err
	}
	switch r.Operation {
	case "create", "cancel", "retry", "stop_run", "accept_anyway", "retry_at", "cancel_task", "task_note":
	default:
		return errors.New("DAG replay operation is invalid")
	}
	max := 64 << 10
	if r.Operation == "create" {
		max = 1 << 20
	}
	if len(r.CanonicalRequest) == 0 || len(r.CanonicalRequest) > max || !json.Valid(r.CanonicalRequest) {
		return errors.New("DAG replay request exceeds its canonical bounds")
	}
	return nil
}

func validateDAGReplayRecord(job Job) (DAGReplayRecord, error) {
	var r DAGReplayRecord
	dec := json.NewDecoder(bytes.NewReader(job.Body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, ErrDAGReplayUnconfirmed
	}
	var trailing any
	if dec.Decode(&trailing) != io.EOF {
		return r, ErrDAGReplayUnconfirmed
	}
	minimumReserve := int64(len(r.CanonicalRequest))*4 + 64<<10
	if r.Version != 1 || r.Generation == 0 || job.Kind != DAGReplayKind || job.ID != dagReplayID(r.PrincipalID, r.CommandID) || r.ReservedBytes != minimumReserve {
		return r, ErrDAGReplayUnconfirmed
	}
	if err := validateDAGReplayRequest(DAGReplayRequest{r.PrincipalID, r.CommandID, r.Operation, r.RunID, r.CanonicalRequest}); err != nil {
		return r, ErrDAGReplayUnconfirmed
	}
	if r.Phase != "intent" && r.Phase != "not_started" && r.Phase != "result" && r.Phase != "refusal" {
		return r, ErrDAGReplayUnconfirmed
	}
	unsettled := r.Phase == "intent" || r.Phase == "not_started"
	if unsettled && job.State != StateHeld || !unsettled && job.State != StateDone {
		return r, ErrDAGReplayUnconfirmed
	}
	if unsettled && len(r.CanonicalResult) != 0 || !unsettled && (len(r.CanonicalResult) == 0 || len(r.CanonicalResult) > 16<<10 || !json.Valid(r.CanonicalResult)) {
		return r, ErrDAGReplayUnconfirmed
	}
	return r, nil
}

// readDAGReplay reads the one retained record a command id names. The record's
// id is derived from the principal and command id, so this is a single keyed
// file read (active or archived home), never a scan of the retained jobs. A
// missing file is "no record" only after this caller has excluded a concurrent
// create, replacement or placement for the same ID.
func (s *Store) readDAGReplay(req DAGReplayRequest) (job Job, found bool, err error) {
	id := dagReplayID(req.PrincipalID, req.CommandID)
	defer s.logDAGReplayIO(id, "read", time.Now(), &err)
	lease, err := s.tryBeginPlacement(id)
	if err != nil {
		return Job{}, false, err
	}
	defer lease.Release()
	job, _, err = lease.readRetained()
	if IsMissing(err) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	return cloneJob(job), true, nil
}

func (s *Store) logDAGReplayIO(id, operation string, started time.Time, err *error) {
	if s == nil {
		return
	}
	cause := "none"
	switch {
	case errors.Is(*err, ErrFinalizationBusy):
		cause = "same_record_busy"
	case errors.Is(*err, errReplayPlacedFirst):
		cause = "record_already_placed"
	case errors.Is(*err, errReplayRetired):
		cause = "record_retired"
	case errors.Is(*err, ErrFinalizationChanged):
		cause = "preimage_changed"
	case errors.Is(*err, errWritePanicked):
		cause = "write_panicked"
	case *err != nil:
		cause = "record_io_failed"
	}
	s.log.Debug("DAG replay record I/O", "module", "jobs", "job_id", id, "operation", operation,
		"elapsed_ms", time.Since(started).Milliseconds(), "cause", cause)
}

// FindDAGReplay resolves original identity and request by one keyed read. Absence
// means this command id has no retained record.
func (s *Store) FindDAGReplay(ctx context.Context, req DAGReplayRequest) (Job, DAGReplayRecord, bool, error) {
	if ctx == nil {
		return Job{}, DAGReplayRecord{}, false, errors.New("DAG replay requires a context")
	}
	if err := validateDAGReplayIdentity(req); err != nil {
		return Job{}, DAGReplayRecord{}, false, err
	}
	found, ok, err := s.readDAGReplay(req)
	if err != nil || !ok {
		return Job{}, DAGReplayRecord{}, false, err
	}
	r, err := validateDAGReplayRecord(found)
	if err != nil {
		return Job{}, DAGReplayRecord{}, false, err
	}
	if r.PrincipalID != req.PrincipalID || r.CommandID != req.CommandID || r.Operation != req.Operation || !bytes.Equal(r.CanonicalRequest, req.CanonicalRequest) {
		return Job{}, DAGReplayRecord{}, false, ErrDAGReplayConflict
	}
	return found, r, true, nil
}

// BeginDAGReplay creates a retained intent before its caller enters any effect.
// An exact existing intent is a hold, not permission to repeat that effect.
// slot.Job is populated before any physical write and must be retained when
// Attempted is true, including panic; Created means the write was confirmed.
// The record id is keyed by the command, so an existing one is found by a
// single read and a racing creator loses on the unique placement check.
func (s *Store) BeginDAGReplay(ctx context.Context, req DAGReplayRequest, slot *DAGReplayBegin) error {
	if ctx == nil || slot == nil {
		return errors.New("DAG replay requires a context and owner slot")
	}
	*slot = DAGReplayBegin{}
	if err := validateDAGReplayRequest(req); err != nil {
		return err
	}
	for tries := 0; tries < 4; tries++ {
		found, ok, err := s.readDAGReplay(req)
		if err != nil {
			return err
		}
		if ok {
			r, err := validateDAGReplayRecord(found)
			if err != nil {
				return err
			}
			if r.PrincipalID != req.PrincipalID || r.CommandID != req.CommandID || r.Operation != req.Operation || !bytes.Equal(r.CanonicalRequest, req.CanonicalRequest) {
				return ErrDAGReplayConflict
			}
			slot.Job, slot.Record = found, r
			return nil
		}
		// The request can occur in both the command fact and the exact run marker.
		reserve := int64(len(req.CanonicalRequest))*4 + 64<<10
		record := DAGReplayRecord{Version: 1, Generation: 1, PrincipalID: req.PrincipalID, CommandID: req.CommandID, Operation: req.Operation, RunID: req.RunID, CanonicalRequest: bytes.Clone(req.CanonicalRequest), Phase: "intent", ReservedBytes: reserve}
		body, err := json.Marshal(record)
		if err != nil {
			return err
		}
		job := PrepareAbsentJob(Job{ID: dagReplayID(req.PrincipalID, req.CommandID), Kind: DAGReplayKind, State: StateHeld, Body: body})
		slot.Job, slot.Record = job, record
		created, attempted, err := s.createDAGReplay(ctx, job, slot)
		if errors.Is(err, errReplayPlacedFirst) && !attempted {
			*slot = DAGReplayBegin{} // another creator placed it first: read it on the next turn
			continue
		}
		if err != nil {
			return err
		}
		if !created {
			return fmt.Errorf("%w: original command placement changed", ErrDAGReplayUnconfirmed)
		}
		slot.Created = true
		return nil
	}
	return errors.New("DAG command record kept being created by other callers")
}
