package seam

// DAGRunWorkspace is the resolved workspace retained at run creation. Agent
// submissions preserve the actual accepted caller snapshot and its revision;
// GUI submissions use the same workspace resolver without inventing a send.
// Historical runs omit this observation rather than resolving today's default.
type DAGRunWorkspace struct {
	Selection      AcceptedWorkspace `json:"selection"`
	ConfigRevision ConfigRevision    `json:"config_revision"`
}
