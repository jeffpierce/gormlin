package seam

import "context"

const OnboardingWorkspaceSchema = "gormlin.onboarding.workspace.v1"

// WorkspaceSelectionStatus is the state of one repository choice.
type WorkspaceSelectionStatus string

const (
	WorkspaceChoosing  WorkspaceSelectionStatus = "choosing"
	WorkspaceSelected  WorkspaceSelectionStatus = "selected"
	WorkspaceCancelled WorkspaceSelectionStatus = "cancelled"
	WorkspaceFailed    WorkspaceSelectionStatus = "failed"
)

// RepositoryAction names what a repository-chooser request asks for.
type RepositoryAction string

const (
	RepositoryActionRead   RepositoryAction = "read"
	RepositoryActionChoose RepositoryAction = "choose"
	RepositoryActionCancel RepositoryAction = "cancel"
)

// RepositoryRequest is the page's request: read is a query, choose and cancel are
// commands that name the selection's command_id.
type RepositoryRequest struct {
	Action    RepositoryAction `json:"action"`
	CommandID string           `json:"command_id,omitempty"`
}

type WorkspaceSelection struct {
	CommandID      string                   `json:"command_id"`
	Status         WorkspaceSelectionStatus `json:"status"`
	Path           string                   `json:"path,omitempty"`
	Cause          string                   `json:"cause,omitempty"`
	ConfigRevision uint64                   `json:"config_revision"`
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
	Close()
}
