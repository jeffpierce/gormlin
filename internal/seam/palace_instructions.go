package seam

import "context"

// PalaceInstructionRef addresses a Palace-owned immutable selected revision.
// It contains no instruction body and is safe for configuration/receipt storage.
type PalaceInstructionRef struct {
	Database string `json:"database"`
	MemoryID int64  `json:"memory_id"`
	Digest   string `json:"digest"`
}

type PalaceInstructionSources struct {
	Persona *PalaceInstructionRef `json:"persona"`
	Role    *PalaceInstructionRef `json:"role"`
}

type PalaceInstructionCapture struct {
	Database          string `json:"database"`
	MemoryID          int64  `json:"memory_id"`
	ExpectedUpdatedAt string `json:"expected_updated_at"`
}

// Snapshot content is transient across the Palace boundary, never ledger data.
type PalaceInstructionSnapshot struct {
	Reference       PalaceInstructionRef `json:"reference"`
	SourceUpdatedAt string               `json:"source_updated_at"`
	Subject         string               `json:"subject"`
	Content         string               `json:"content"`
}

type PalaceInstructionResolver interface {
	ResolveInstruction(context.Context, PalaceInstructionRef) (PalaceInstructionSnapshot, error)
}

type PalaceInstructionStore interface {
	PalaceInstructionResolver
	CaptureInstruction(context.Context, PalaceInstructionCapture) (PalaceInstructionSnapshot, error)
}

func ClonePalaceInstructionRef(ref *PalaceInstructionRef) *PalaceInstructionRef {
	if ref == nil {
		return nil
	}
	copy := *ref
	return &copy
}
