//go:build !palacescale

package palace

// Every state commit any test in this package makes (embed, auto_embed,
// index_run and graph frames) is checked here: its frame, after a gob round
// trip, replayed onto its base by the same code a reopen runs, must give
// exactly the candidate the commit publishes. A frame
// that left out something its commit changed would otherwise only show after
// a restart, as lost state. The scale harness (tag palacescale) leaves it off:
// it encodes the whole engine twice per commit.

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"reflect"
)

func init() { stateFrameVerify = verifyStateFrame }

func verifyStateFrame(base, candidate *snapshotData, frame journalFrame) {
	frame.Sequence, frame.Database = base.AppliedWALSequence+1, candidate.Name
	frame.NextID, frame.GraphRevision = candidate.NextID, candidate.GraphRevision
	var wire bytes.Buffer
	if err := gob.NewEncoder(&wire).Encode(frame); err != nil {
		panic(fmt.Sprintf("state frame %s does not encode: %v", frame.Action, err))
	}
	var decoded journalFrame
	if err := gob.NewDecoder(&wire).Decode(&decoded); err != nil {
		panic(fmt.Sprintf("state frame %s does not decode: %v", frame.Action, err))
	}
	replayed := cloneSnapshot(base)
	if err := applyJournalFrame(replayed, decoded); err != nil {
		panic(fmt.Sprintf("state frame %s does not replay onto its base: %v", frame.Action, err))
	}
	want := *candidate
	want.AppliedWALSequence = frame.Sequence
	if field := firstEngineDifference(snapshotImage(replayed), snapshotImage(&want)); field != "" {
		panic(fmt.Sprintf("state frame %s replays to a different engine than its commit published: %s differs", frame.Action, field))
	}
}

func snapshotImage(engine *snapshotData) *snapshotData {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(engine); err != nil {
		panic(err)
	}
	var out snapshotData
	if err := gob.NewDecoder(&buf).Decode(&out); err != nil {
		panic(err)
	}
	return &out
}

// firstEngineDifference names the first top-level field of two engine images
// that differs, or "".
func firstEngineDifference(a, b *snapshotData) string {
	va, vb := reflect.ValueOf(a).Elem(), reflect.ValueOf(b).Elem()
	for i := 0; i < va.NumField(); i++ {
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			return va.Type().Field(i).Name
		}
	}
	return ""
}
