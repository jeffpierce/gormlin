package contextplan

import (
	"encoding/json"
	"errors"
	"fmt"
)

const retainedEnvelopeLimit = 256 << 10

// ErrRetainedNarrativeTooLarge is a generated summary too large to seal even
// with no exact excerpts at all. Retained source never causes it.
var ErrRetainedNarrativeTooLarge = errors.New("the generated summary alone is over the retained envelope bound")

// RetainedDrop records the exact excerpts the envelope bound removed from
// model context, across every seal of the chain. They are always the oldest:
// ids FirstID through LastID, from FirstSource through LastSource. Only model
// context loses them; the durable conversation transcript keeps that text.
type RetainedDrop struct {
	Count       int    `json:"count"`
	Bytes       int    `json:"bytes"`
	FirstID     int    `json:"first_id"`
	LastID      int    `json:"last_id"`
	FirstSource string `json:"first_source"`
	LastSource  string `json:"last_source"`
}

// RetainedSeal describes one seal in counts only, never text.
type RetainedSeal struct {
	Kept, KeptBytes       int
	Dropped, DroppedBytes int // removed by this seal
	TotalDropped          int // removed by every seal of the chain
	EnvelopeBytes, Limit  int
}

// SealRetainedSummary keeps exact host excerpts outside the generated prose,
// and writes each short span's retained text inline where the narrative names
// it. When the narrative and every excerpt exceed the envelope bound, it keeps
// the newest excerpts that fit and drops the oldest, adding them to prior's record.
func SealRetainedSummary(narrative string, retained []RetainedSourceExcerpt, prior *RetainedDrop) (string, RetainedSeal, error) {
	narrative = renderNarrative(narrative, retained)
	last := 0
	if prior != nil {
		last = prior.LastID
	}
	spans := make([]retainedSpanWire, len(retained))
	for i, item := range retained {
		if item.Source == "" || item.Text == "" || item.ID <= last {
			return "", RetainedSeal{}, errors.New("retained source is missing its coordinate, id, or text")
		}
		last = item.ID
		spans[i] = retainedSpanWire{Ref: retainedPlaceholder(item.ID), Part: item.Part, retainedTextWire: encodeRetainedText(item.Text, false)}
	}
	seal := func(drop int) ([]byte, *RetainedDrop, error) {
		dropped := addDropped(prior, retained[:drop])
		body, err := json.Marshal(retainedEnvelopeWire{Format: retainedEnvelopeFormat, Narrative: narrative,
			Retained: groupRetained(retained[drop:], spans[drop:]), Dropped: dropped})
		if err != nil {
			return nil, nil, errors.New("could not encode retained summary")
		}
		return body, dropped, nil
	}
	drop := 0
	body, dropped, err := seal(0)
	if err == nil && len(body) > retainedEnvelopeLimit {
		bare, _, bareErr := seal(len(retained))
		if bareErr != nil {
			return "", RetainedSeal{}, bareErr
		}
		if len(bare) > retainedEnvelopeLimit {
			return "", RetainedSeal{}, fmt.Errorf("%w: %d bytes with no excerpts, limit %d", ErrRetainedNarrativeTooLarge, len(bare), retainedEnvelopeLimit)
		}
		low, high := 1, len(retained) // the fewest oldest excerpts whose drop fits
		for low < high {
			middle := low + (high-low)/2
			if candidate, _, _ := seal(middle); len(candidate) <= retainedEnvelopeLimit {
				high = middle
			} else {
				low = middle + 1
			}
		}
		drop = low
		body, dropped, err = seal(drop)
	}
	if err != nil {
		return "", RetainedSeal{}, err
	}
	report := RetainedSeal{Kept: len(retained) - drop, Dropped: drop, EnvelopeBytes: len(body), Limit: retainedEnvelopeLimit}
	for i, item := range retained {
		if i < drop {
			report.DroppedBytes += len(item.Text)
		} else {
			report.KeptBytes += len(item.Text)
		}
	}
	if dropped != nil {
		report.TotalDropped = dropped.Count
	}
	return string(body), report, nil
}

// addDropped extends a chain's drop record with the oldest excerpts of this
// seal. The ids stay contiguous because only the oldest are ever dropped.
func addDropped(prior *RetainedDrop, oldest []RetainedSourceExcerpt) *RetainedDrop {
	if len(oldest) == 0 {
		return prior
	}
	out := RetainedDrop{FirstID: oldest[0].ID, FirstSource: oldest[0].coordinate()}
	if prior != nil {
		out = *prior
	}
	for _, item := range oldest {
		out.Count++
		out.Bytes += len(item.Text)
	}
	newest := oldest[len(oldest)-1]
	out.LastID, out.LastSource = newest.ID, newest.coordinate()
	return &out
}
