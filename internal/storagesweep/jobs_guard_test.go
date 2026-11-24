package storagesweep

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestRuleReadsRestoreEvidenceOnlyForOldInlineCommand(t *testing.T) {
	cutoff := time.Now()
	diskErr := errors.New("invalid restore timestamp")
	for _, tc := range []struct {
		name           string
		jobTime, stamp time.Time
		stampErr       error
		body           string
		want           string
		reads          int
	}{
		{"unknown age", time.Time{}, time.Time{}, nil, `{"record":{"job_id":"j"}}`, "age_unknown", 0},
		{"cutoff", cutoff, time.Time{}, nil, `{"record":{"job_id":"j"}}`, "too_young", 0},
		{"invalid body", cutoff.Add(-time.Hour), time.Time{}, nil, `{"`, "invalid_body", 0},
		{"wrong record", cutoff.Add(-time.Hour), time.Time{}, nil, `{"record":{"job_id":"other"}}`, "invalid_body", 0},
		{"restore unreadable", cutoff.Add(-time.Hour), time.Time{}, diskErr, `{"record":{"job_id":"j"}}`, "restore_stamp_unreadable", 1},
		{"restore recent", cutoff.Add(-time.Hour), cutoff.Add(time.Second), nil, `{"record":{"job_id":"j"}}`, "recently_restored", 1},
		{"restore at cutoff", cutoff.Add(-time.Hour), cutoff, nil, `{"record":{"job_id":"j"}}`, "", 1},
		{"never restored", cutoff.Add(-time.Hour), time.Time{}, nil, `{"record":{"job_id":"j"}}`, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			check := archiveRule(cutoff, func(id string) (time.Time, bool, error) {
				if id != "j" {
					t.Fatalf("read stamp for %q", id)
				}
				reads++
				return tc.stamp, !tc.stamp.IsZero(), tc.stampErr
			})
			err := check(jobfiles.Job{Kind: "command", ID: "j", State: jobfiles.StateDone, CreatedAt: tc.jobTime, Body: json.RawMessage(tc.body)})
			if reads != tc.reads {
				t.Errorf("stamp reads = %d, want %d", reads, tc.reads)
			}
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var r refusal
			if !errors.As(err, &r) || r.code != tc.want {
				t.Errorf("refusal = %v, want %s", err, tc.want)
			}
			if tc.stampErr != nil && !errors.Is(err, tc.stampErr) {
				t.Errorf("lost stamp error: %v", err)
			}
		})
	}
}
