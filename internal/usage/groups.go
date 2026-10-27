package usage

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type groupProjection struct {
	index         map[string]int
	bucketIndexes []map[string]int
}

func newGroupProjection() *groupProjection { return &groupProjection{index: map[string]int{}} }

func (g *groupProjection) add(groups *[]seam.UsageGroup, id string, v seam.UsageAttemptView) error {
	index, ok := g.index[id]
	if !ok {
		index = len(*groups)
		g.index[id] = index
		*groups = append(*groups, seam.UsageGroup{ID: id, Buckets: []seam.UsageBucket{}})
		g.bucketIndexes = append(g.bucketIndexes, map[string]int{})
	}
	group := &(*groups)[index]
	if err := accumulate(&group.Totals, v); err != nil {
		return err
	}
	if group.StartedAt == nil || v.Attribution.AdmittedAt.Before(*group.StartedAt) {
		started := v.Attribution.AdmittedAt
		group.StartedAt = &started
	}
	if v.FinishedAt != nil && (group.EndedAt == nil || v.FinishedAt.After(*group.EndedAt)) {
		ended := *v.FinishedAt
		group.EndedAt = &ended
	}
	return addBucket(&group.Buckets, g.bucketIndexes[index], v)
}

func addBucket(buckets *[]seam.UsageBucket, indexes map[string]int, v seam.UsageAttemptView) error {
	b := bucketFor(v)
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	key := string(raw)
	index, ok := indexes[key]
	if !ok {
		index = len(*buckets)
		indexes[key] = index
		*buckets = append(*buckets, b)
	}
	return accumulate(&(*buckets)[index].Totals, v)
}
