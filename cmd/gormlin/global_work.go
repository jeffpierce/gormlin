package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// composedGlobalWorkReader keeps native Palace maintenance in the aggregate
// count without pretending it is conversation work. Its detail authority is
// the native Memory Bank index reader.
type composedGlobalWorkReader struct {
	conversation seam.GlobalWorkReader
	index        seam.PalaceIndexActivityReader
}

func newGlobalWorkReader(conversation seam.GlobalWorkReader, index seam.PalaceIndexActivityReader) seam.GlobalWorkReader {
	return composedGlobalWorkReader{conversation: conversation, index: index}
}

func (r composedGlobalWorkReader) GlobalWorkCounts(ctx context.Context) (seam.GlobalWorkCounts, error) {
	if r.conversation == nil {
		return seam.GlobalWorkCounts{}, fmt.Errorf("conversation global work reader is unavailable")
	}
	if r.index == nil {
		return seam.GlobalWorkCounts{}, fmt.Errorf("native Palace index activity reader is unavailable")
	}
	counts, err := r.conversation.GlobalWorkCounts(ctx)
	if err != nil {
		return counts, err
	}
	activity, err := r.index.ReadIndexActivity(ctx)
	if err != nil {
		return seam.GlobalWorkCounts{}, err
	}
	if !activity.Available || activity.Closing || activity.Truncated {
		return seam.GlobalWorkCounts{}, fmt.Errorf("native Palace index activity is unavailable")
	}
	for _, run := range activity.Runs {
		switch run.State {
		case "queued", "running", "stopping":
			counts.Running++
		case "interrupted", "failed", "unavailable":
			counts.Unobserved++
		}
	}
	return counts, nil
}
