package seam

import "context"

// PalaceDatabaseCreator is the sole typed catalog writer. Databases remains a
// pure query on PalaceStore; neither memory CRUD nor a profile edit creates one.
type PalaceDatabaseCreator interface {
	CreateDatabase(context.Context, PalaceDatabaseCreate) (PalaceDatabaseCreateReceipt, error)
}

type PalaceDatabaseCreate struct {
	CommandID   string `json:"command_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type PalaceDatabaseCreateReceipt struct {
	CommandID string         `json:"command_id"`
	Database  PalaceDatabase `json:"database"`
	SavedAt   string         `json:"saved_at"`
	Replayed  bool           `json:"replayed"`
}
