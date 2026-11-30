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
