package seam

import (
	"context"
	"time"
)

// CommandJobActivity is current host ownership, not retained admission or an
// assertion that the command root alone represents its whole process group.
type CommandJobActivity struct {
	JobTarget
	Owner            HostProcessIdentity
	HostID           OpaqueID
	OperationID      OpaqueID
	StandingAgentID  OpaqueID
	ConversationID   OpaqueID
	WorkingDirectory string
	ProcessComplete  bool
	Shutdown         bool
}

type CommandJobActivitySnapshot struct {
	Jobs       []CommandJobActivity
	ObservedAt time.Time
	Available  bool
	Closing    bool
	Truncated  bool
}

// Sample before fresh durable lifecycle rows so terminal settlement wins.
// Reading must not launch, recover, cancel or settle any job.
type CommandJobActivityReader interface {
	ReadActiveCommandJobs(context.Context) (CommandJobActivitySnapshot, error)
}

// CommandJobWorkdirFence is the reader that also owns command admission. While
// the release func is outstanding no new command may start inside path, and the
// snapshot includes every start that was already in flight, so a caller that
// deletes path after checking the snapshot cannot race an admission.
type CommandJobWorkdirFence interface {
	CommandJobActivityReader
	FenceCommandWorkdir(ctx context.Context, path string) (CommandJobActivitySnapshot, func(), error)
}
