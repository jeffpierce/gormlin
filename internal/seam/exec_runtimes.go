package seam

import "time"

// ExecRuntimeObservation describes host discovery for one named interpreter.
// Desired overrides live in ConfigView.ExecRuntimes; these are observed facts.
type ExecRuntimeObservation struct {
	RuntimeID  string `json:"runtime_id"`
	State      string `json:"state"`
	Executable string `json:"executable,omitempty"`
	Source     string `json:"source,omitempty"`
	Cause      string `json:"cause,omitempty"`
}

// ExecRuntimeSnapshot belongs to one immutable configuration revision. It is
// not a command execution or evidence that a particular command succeeded.
type ExecRuntimeSnapshot struct {
	ConfigRevision uint64                   `json:"config_revision"`
	ObservedAt     time.Time                `json:"observed_at"`
	Runtimes       []ExecRuntimeObservation `json:"runtimes"`
}
