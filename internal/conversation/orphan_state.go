package conversation

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Orphan recovery state lives in the process: a host process identity is only
// meaningful while the incarnation that registered it runs.

type endpointProcessRecord struct {
	Identity seam.HostProcessIdentity
}

type orphanReleaseRecord struct {
	CommandID         seam.OpaqueID
	SourceOperationID seam.OpaqueID
	Raw               string
	Reply             seam.OrphanReleaseReply
	RequestDigest     [32]byte
	RequestQualified  bool
	Complete          bool
}

var orphanMem = struct {
	mu        sync.Mutex
	processes map[seam.OpaqueID]endpointProcessRecord
	releases  map[seam.OpaqueID]orphanReleaseRecord // by command id
}{
	processes: map[seam.OpaqueID]endpointProcessRecord{},
	releases:  map[seam.OpaqueID]orphanReleaseRecord{},
}

func orphanProcess(endpoint seam.OpaqueID) (endpointProcessRecord, bool) {
	orphanMem.mu.Lock()
	defer orphanMem.mu.Unlock()
	rec, ok := orphanMem.processes[endpoint]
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
