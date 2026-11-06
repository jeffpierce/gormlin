package contextplan

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSealKeepsNewestExcerptsAndRecordsTheOldestDropped(t *testing.T) {
	excerpt := func(id int) RetainedSourceExcerpt {
		return RetainedSourceExcerpt{ID: id, Source: fmt.Sprintf("sha256:d#removed_source_data[%d].user_data[0].text", id),
			Part: "bytes:0-102400", Text: strings.Repeat(fmt.Sprint(id%10), 100<<10)}
	}
	first := []RetainedSourceExcerpt{excerpt(1), excerpt(2), excerpt(3), excerpt(4), excerpt(5)}
	sealed, seal, err := SealRetainedSummary("narrative ⟦R5⟧", first, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) > retainedEnvelopeLimit || seal.Dropped != 3 || seal.Kept != 2 || seal.DroppedBytes != 3*100<<10 || seal.Limit != retainedEnvelopeLimit {
		t.Fatalf("seal = %+v, envelope %d bytes", seal, len(sealed))
	}
	envelope, err := decodeRetainedEnvelope(sealed)
	if err != nil {
		t.Fatal(err)
	}
	want := RetainedDrop{Count: 3, Bytes: 3 * 100 << 10, FirstID: 1, LastID: 3,
		FirstSource: first[0].coordinate(), LastSource: first[2].coordinate()}
	if envelope.Dropped == nil || *envelope.Dropped != want || len(envelope.Retained) != 2 || envelope.Retained[0] != first[3] || envelope.Retained[1] != first[4] {
		t.Fatalf("decoded drop %+v, kept %d", envelope.Dropped, len(envelope.Retained))
	}

	next := append(append([]RetainedSourceExcerpt(nil), envelope.Retained...), excerpt(6), excerpt(7))
	again, seal, err := SealRetainedSummary("narrative two", next, envelope.Dropped)
	if err != nil {
		t.Fatal(err)
	}
	carried, _ := decodeRetainedEnvelope(again)
	if seal.Dropped != 2 || seal.TotalDropped != 5 || carried.Dropped.FirstID != 1 || carried.Dropped.LastID != 5 ||
		carried.Dropped.FirstSource != first[0].coordinate() || carried.lastID() != 7 {
		t.Fatalf("second seal %+v drop %+v", seal, carried.Dropped)
	}

	if _, _, err := SealRetainedSummary(strings.Repeat("n", 300<<10), first, nil); !errors.Is(err, ErrRetainedNarrativeTooLarge) {
		t.Fatalf("oversized narrative error = %v", err)
	}
	if _, _, err := SealRetainedSummary("n", []RetainedSourceExcerpt{excerpt(2), excerpt(1)}, nil); err == nil {
		t.Fatal("out-of-order excerpt ids were sealed")
	}
}
