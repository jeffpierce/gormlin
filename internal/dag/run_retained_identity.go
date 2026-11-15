package dag

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// retainedRunMatches compares the saved representation after independently
// qualifying the run/job owner. Host-only attachment authority is not present
// in that representation; an unexpected live value cannot be inferred from it.
func retainedRunMatches(job jobfiles.Job, run *runDoc) error {
	return compareRetainedRun(job, run, false)
}

// retainedRunMatchesBoot permits an observed envelope state/cause discrepancy
// for the existing boot repair; all other identity still requires qualification.
func retainedRunMatchesBoot(job jobfiles.Job, run *runDoc) error {
	return compareRetainedRun(job, run, true)
}

func compareRetainedRun(job jobfiles.Job, run *runDoc, bootRepair bool) error {
	if run == nil || job.ID != string(run.RunID) || job.Kind != kindDAG || job.Owner.ConversationID != string(run.Parent.ConversationID) || job.Owner.StandingAgentID != string(run.Parent.StandingAgentID) {
		return fmt.Errorf("the retained DAG run owner differs")
	}
	wantState := envelopeState(run)
	created := parseTime(run.CreatedAt)
	if job.Title != run.Title || (!bootRepair && (job.State != wantState || job.Cause != runCause(run, wantState))) || created.IsZero() || !job.CreatedAt.Equal(created) || job.UpdatedAt.IsZero() {
		return fmt.Errorf("the retained DAG run envelope differs")
	}
	for _, task := range run.Tasks {
		if task == nil {
			return fmt.Errorf("the DAG task is unavailable")
		}
		for _, attempt := range task.Attempts {
			if attempt == nil {
				return fmt.Errorf("the DAG attempt is unavailable")
			}
		}
	}
	if hasUnretainedRunFields(reflect.ValueOf(run), make(map[uintptr]bool)) {
		return fmt.Errorf("the run contains live authority or metadata not retained in the job")
	}
	var retained runDoc
	decoder := json.NewDecoder(bytes.NewReader(job.Body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&retained); err != nil {
		return fmt.Errorf("decode retained DAG run: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("the retained DAG run has trailing data")
	}
	want, err := json.Marshal(run)
	if err != nil {
		return err
	}
	got, err := json.Marshal(&retained)
	if err != nil {
		return err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, job.Body); err != nil || !bytes.Equal(compact.Bytes(), got) {
		return fmt.Errorf("the retained DAG run has unqualified or noncanonical fields")
	}
	if !bytes.Equal(want, got) {
		return fmt.Errorf("the retained DAG run changed")
	}
	return nil
}

// A nonzero json:"-" field cannot be proven from a job envelope. Traverse
// the typed run tree rather than assuming a single host-only field is enough.
func hasUnretainedRunFields(v reflect.Value, seen map[uintptr]bool) bool {
	if !v.IsValid() {
		return false
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return false
		}
		return hasUnretainedRunFields(v.Elem(), seen)
	case reflect.Pointer:
		if v.IsNil() {
			return false
		}
		p := v.Pointer()
		if seen[p] {
			return false
		}
		seen[p] = true
		return hasUnretainedRunFields(v.Elem(), seen)
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			field := t.Field(i)
			if field.PkgPath != "" {
				continue
			}
			if strings.Split(field.Tag.Get("json"), ",")[0] == "-" {
				if !v.Field(i).IsZero() {
					return true
				}
				continue
			}
			if hasUnretainedRunFields(v.Field(i), seen) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return false
		}
		for i := 0; i < v.Len(); i++ {
			if hasUnretainedRunFields(v.Index(i), seen) {
				return true
			}
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			if hasUnretainedRunFields(iter.Value(), seen) {
				return true
			}
		}
	}
	return false
}
