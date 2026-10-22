package seam

import "context"

type PalaceDatabase struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

type PalaceMemory struct {
	ID           int64    `json:"id"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
	MemoryType   string   `json:"memory_type"`
	Subject      string   `json:"subject"`
	Content      string   `json:"content"`
	Keywords     []string `json:"keywords,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Foundational bool     `json:"foundational"`
	Archived     bool     `json:"archived"`
	// WrittenBy is OUTPUT provenance, set only by the Store on get/receipt/
	// Recent rows. Nothing a caller sends is read from it: the Store ignores
	// it on input and excludes it from every request digest.
	WrittenBy *WrittenBy `json:"written_by,omitempty"`
}

type PalaceStore interface {
	Databases(context.Context) ([]PalaceDatabase, string, error)
	Recent(context.Context, string, int) ([]PalaceMemory, error)
	Set(context.Context, string, PalaceMemory) (PalaceMemory, error)
}
