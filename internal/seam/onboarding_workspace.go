package seam

import "context"

const OnboardingWorkspaceSchema = "gormlin.onboarding.workspace.v1"

type WorkspaceSelection struct {
	CommandID      string `json:"command_id"`
	Status         string `json:"status"`
	Path           string `json:"path,omitempty"`
	Cause          string `json:"cause,omitempty"`
	ConfigRevision uint64 `json:"config_revision"`
}

type WorkspaceSnapshot struct {
	SchemaVersion      string              `json:"schema_version"`
	ConfigRevision     uint64              `json:"config_revision"`
	Path               string              `json:"path"`
	Source             string              `json:"source"`
	RepositoryObserved bool                `json:"repository_observed"`
	ObservedAt         string              `json:"observed_at"`
	Selection          *WorkspaceSelection `json:"selection,omitempty"`
	SelectionError     string              `json:"selection_error,omitempty"`
}

type WorkspaceChooser interface {
	Read(context.Context, string) (WorkspaceSnapshot, error)
	Choose(context.Context, string) (WorkspaceSnapshot, error)
	Cancel(context.Context, string) (WorkspaceSnapshot, error)
	Owner() OpaqueID
	Close()
}
