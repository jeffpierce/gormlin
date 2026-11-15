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
	"unicode/utf8"
)

// DAGReplayKind is an internal retained command fact, not a runnable job.
// Its envelope is kept after run deletion and may contain task instructions.
const DAGReplayKind = "dag_command"

var (
	ErrDAGReplayConflict    = errors.New("DAG command identity was already used for a different request")
	ErrDAGReplayCapacity    = errors.New("DAG replay capacity is full; this command was not admitted")
	ErrDAGReplayUnconfirmed = errors.New("DAG replay history or its original write is unconfirmed")
)

type DAGReplayLimits struct {
	TotalBytes  int64
	MaxRecords  int
	PerRunBytes int64
}

func DefaultDAGReplayLimits() DAGReplayLimits {
	return DAGReplayLimits{TotalBytes: 256 << 20, MaxRecords: 4096, PerRunBytes: 32 << 20}
}

func (l DAGReplayLimits) Validate() error {
	if l.TotalBytes < 1 || l.TotalBytes > 64<<30 || l.MaxRecords < 1 || l.MaxRecords > 1_000_000 || l.PerRunBytes < 1 || l.PerRunBytes > 256<<20 {
		return errors.New("DAG replay limits are outside their supported bounds")
	}
	return nil
}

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
	case "create", "cancel", "retry", "stop_run", "accept_anyway", "retry_at", "cancel_task":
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

// FindDAGReplay resolves original identity and request before any mutable
// target or capacity checks. Absence is valid only for the strictly scanned
// intact in-process inventory; it cannot prove externally deleted history.
func (s *Store) FindDAGReplay(ctx context.Context, req DAGReplayRequest) (Job, DAGReplayRecord, bool, error) {
	if ctx == nil {
		return Job{}, DAGReplayRecord{}, false, errors.New("DAG replay requires a context")
	}
	if err := validateDAGReplayIdentity(req); err != nil {
		return Job{}, DAGReplayRecord{}, false, err
	}
	found, _, _, _, _, err := s.scanDAGReplay(ctx, req)
	if err != nil || found == nil {
		return Job{}, DAGReplayRecord{}, false, err
	}
	r, err := validateDAGReplayRecord(*found)
	if err != nil {
		return Job{}, DAGReplayRecord{}, false, err
	}
	if r.PrincipalID != req.PrincipalID || r.CommandID != req.CommandID || r.Operation != req.Operation || !bytes.Equal(r.CanonicalRequest, req.CanonicalRequest) {
		return Job{}, DAGReplayRecord{}, false, ErrDAGReplayConflict
	}
	return cloneJob(*found), r, true, nil
}

// BeginDAGReplay creates a retained intent before its caller enters any effect.
// An exact existing intent is a hold, not permission to repeat that effect.
// slot.Job is populated before any physical write and must be retained when
// Attempted is true, including panic; Created means the write was confirmed.
func (s *Store) BeginDAGReplay(ctx context.Context, req DAGReplayRequest, limits DAGReplayLimits, slot *DAGReplayBegin) error {
	if ctx == nil || slot == nil {
		return errors.New("DAG replay requires a context and owner slot")
	}
	*slot = DAGReplayBegin{}
	if err := validateDAGReplayRequest(req); err != nil {
		return err
	}
	if err := limits.Validate(); err != nil {
		return err
	}
	for tries := 0; tries < 4; tries++ {
		found, used, perRun, count, stamp, err := s.scanDAGReplay(ctx, req)
		if errors.Is(err, ErrRetainedChanged) {
			continue
		}
		if err != nil {
			return err
		}
		if found != nil {
			r, err := validateDAGReplayRecord(*found)
			if err != nil {
				return err
			}
			if r.PrincipalID != req.PrincipalID || r.CommandID != req.CommandID || r.Operation != req.Operation || !bytes.Equal(r.CanonicalRequest, req.CanonicalRequest) {
				return ErrDAGReplayConflict
			}
			slot.Job, slot.Record = cloneJob(*found), r
			return nil
		}
		// The original request can occur in both the command fact and the
		// exact run marker. Account for both base64-encoded copies plus the
		// bounded result and envelope metadata before entering any effect.
		reserve := int64(len(req.CanonicalRequest))*4 + 64<<10
		if count >= limits.MaxRecords || reserve > limits.TotalBytes-used || req.RunID != "" && reserve > limits.PerRunBytes-perRun {
			return ErrDAGReplayCapacity
		}
		record := DAGReplayRecord{Version: 1, Generation: 1, PrincipalID: req.PrincipalID, CommandID: req.CommandID, Operation: req.Operation, RunID: req.RunID, CanonicalRequest: bytes.Clone(req.CanonicalRequest), Phase: "intent", ReservedBytes: reserve}
		body, err := json.Marshal(record)
		if err != nil {
			return err
		}
		job := PrepareAbsentJob(Job{ID: dagReplayID(req.PrincipalID, req.CommandID), Kind: DAGReplayKind, State: StateHeld, Body: body})
		slot.Job, slot.Record = job, record
		created, attempted, err := s.createDAGReplayAtStamp(ctx, stamp, job, slot)
		if err == ErrRetainedChanged && !attempted {
			*slot = DAGReplayBegin{}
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
	return ErrRetainedChanged
}
