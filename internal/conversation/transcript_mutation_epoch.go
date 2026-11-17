package conversation

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// A process-local epoch orders transcript mutation attempts with a short
// authority commit. It is not evidence about external writers or processes.
// Readers must validate retained files separately before using a token.
type transcriptMutationEpoch struct {
	mu      sync.Mutex
	version uint64
	active  uint64
}

var transcriptMutationEpochs sync.Map // canonical transcript root -> *transcriptMutationEpoch

func transcriptEpochFor(files *TranscriptFiles) *transcriptMutationEpoch {
	root := filepath.Clean(files.root)
	if files.epochRoot != "" {
		root = filepath.Clean(files.epochRoot)
	}
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	value, _ := transcriptMutationEpochs.LoadOrStore(root, &transcriptMutationEpoch{})
	return value.(*transcriptMutationEpoch)
}

// beginTranscriptMutation must precede any attempt to change bytes, placement,
// or durability uncertainty. No epoch lock is held while I/O is performed.
func beginTranscriptMutation(files *TranscriptFiles) func() {
	epoch := transcriptEpochFor(files)
	epoch.mu.Lock()
	epoch.version++
	epoch.active++
	epoch.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			epoch.mu.Lock()
			epoch.version++
			epoch.active--
			epoch.mu.Unlock()
			signalWork(WorkChangeTranscript)
		})
	}
}

func transcriptEpochSnapshot(files *TranscriptFiles) (uint64, bool) {
	epoch := transcriptEpochFor(files)
	epoch.mu.Lock()
	defer epoch.mu.Unlock()
	return epoch.version, epoch.active == 0
}

// lockTranscriptEpoch is a short in-memory check only. The caller must not
// perform I/O or invoke callbacks until it has released the returned lock.
func lockTranscriptEpoch(files *TranscriptFiles, version uint64) (func(), bool) {
	epoch := transcriptEpochFor(files)
	epoch.mu.Lock()
	if epoch.active != 0 || epoch.version != version {
		epoch.mu.Unlock()
		return nil, false
	}
	return epoch.mu.Unlock, true
}
