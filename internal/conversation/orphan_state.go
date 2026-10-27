package conversation

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Orphan recovery state lives in the process: a host process identity is only
// meaningful while the incarnation that registered it runs, and an owner
// observation is evidence for one release attempt. Nothing here is written to
// disk.

type endpointProcessRecord struct {
	Generation int64
	Identity   seam.HostProcessIdentity
}

type orphanObservationRecord struct {
	OperationID    seam.OpaqueID
	ConversationID seam.OpaqueID
	HeadID         seam.OpaqueID
	Generation     int
	AttachmentID   seam.OpaqueID
	RequestJSON    string
	Owner          seam.SurfaceEndpoint
	Identity       seam.HostProcessIdentity
	Observation    seam.HostProcessObservation
	View           seam.OrphanInspection
	Purpose        string
}

type orphanReleaseRecord struct {
	CommandID          seam.OpaqueID
	SourceOperationID  seam.OpaqueID
	PriorObservationID seam.OpaqueID
	FreshObservationID seam.OpaqueID
	Raw                string
	Reply              seam.OrphanReleaseReply
}

var orphanMem = struct {
	mu           sync.Mutex
	processes    map[seam.OpaqueID]endpointProcessRecord
	observations map[seam.OpaqueID]orphanObservationRecord
	releases     map[seam.OpaqueID]orphanReleaseRecord // by command id
}{
	processes:    map[seam.OpaqueID]endpointProcessRecord{},
	observations: map[seam.OpaqueID]orphanObservationRecord{},
	releases:     map[seam.OpaqueID]orphanReleaseRecord{},
}

func orphanProcess(endpoint seam.OpaqueID) (endpointProcessRecord, bool) {
	orphanMem.mu.Lock()
	defer orphanMem.mu.Unlock()
	rec, ok := orphanMem.processes[endpoint]
	return rec, ok
}

func orphanObservation(id seam.OpaqueID) (orphanObservationRecord, bool) {
	orphanMem.mu.Lock()
	defer orphanMem.mu.Unlock()
	rec, ok := orphanMem.observations[id]
	return rec, ok
}

func orphanReleaseForSource(op seam.OpaqueID) (orphanReleaseRecord, bool) {
	orphanMem.mu.Lock()
	defer orphanMem.mu.Unlock()
	for _, rec := range orphanMem.releases {
		if rec.SourceOperationID == op {
			return rec, true
		}
	}
	return orphanReleaseRecord{}, false
}

func orphanReleaseByCommand(cmd seam.OpaqueID) (orphanReleaseRecord, bool) {
	orphanMem.mu.Lock()
	defer orphanMem.mu.Unlock()
	rec, ok := orphanMem.releases[cmd]
	return rec, ok
}
