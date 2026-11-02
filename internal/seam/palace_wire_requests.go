package seam

// Palace wire bodies that routes used to build inline. Naming them lets the
// generated TypeScript layer type both directions of the legacy Palace routes.

// PalaceDatabasesReply is the reply to gormlin.palace.databases.v1.
type PalaceDatabasesReply struct {
	Databases       []PalaceDatabase `json:"databases"`
	DefaultDatabase string           `json:"default_database"`
}

// PalaceRecentRequest is the payload of gormlin.palace.recent.v1.
type PalaceRecentRequest struct {
	Database string `json:"database"`
	Limit    int    `json:"limit"`
}

// PalaceRecentReply is the reply to gormlin.palace.recent.v1.
type PalaceRecentReply struct {
	Database string         `json:"database"`
	Memories []PalaceMemory `json:"memories"`
}

// PalaceSetRequest is the payload of the legacy gormlin.palace.set.v1 write.
// The reply is the saved PalaceMemory.
type PalaceSetRequest struct {
	Database string       `json:"database"`
	Memory   PalaceMemory `json:"memory"`
}

// PalaceMemoryGetRequest is the payload of gormlin.palace.memory.get.v1.
type PalaceMemoryGetRequest struct {
	Database string `json:"database"`
	MemoryID int64  `json:"memory_id"`
}

// PalaceRecallAction selects the single- or multi-database recall call.
type PalaceRecallAction string

const (
	PalaceRecallActionSingle PalaceRecallAction = "single"
	PalaceRecallActionMany   PalaceRecallAction = "many"
)

// PalaceRecallRequest is the one wire body both recall actions share. Database
// and Databases are mutually exclusive; the route refuses a mismatch.
type PalaceRecallRequest struct {
	Action    PalaceRecallAction `json:"action"`
	Database  string             `json:"database,omitempty"`
	Databases []string           `json:"databases,omitempty"`
	RecallOptions
}
