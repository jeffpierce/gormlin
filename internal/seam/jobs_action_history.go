package seam

import "context"

// JobActionPageQuery reads one exact job attempt's control history, newest
// first. An opaque cursor continues toward older actions, even if new actions
// are added while the operator is browsing.
type JobActionPageQuery struct {
	JobTarget
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type JobActionPage struct {
	Actions          []JobAction `json:"actions"`
	NextCursor       string      `json:"next_cursor,omitempty"`
	IncompleteReason string      `json:"incomplete_reason,omitempty"`
}

// JobActionPageRepository is the job owner's durable, bounded history read.
type JobActionPageRepository interface {
	ActionPage(context.Context, JobTarget, string, int) (JobActionPage, error)
}

// JobActionPageReader qualifies the actor before exposing history to a client.
type JobActionPageReader interface {
	ActionsPage(context.Context, JobControlActor, JobActionPageQuery) (JobActionPage, error)
}
