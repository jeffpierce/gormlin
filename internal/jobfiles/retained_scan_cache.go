package jobfiles

import (
	"io/fs"
	"time"
)

// A retained scan opens an envelope file only when it changed since a scan
// last read it. Each envelope a scan read is kept with the identity its
// directory listing gave it (size and modification time). A later scan that
// lists the same identity answers from the kept entry. Another identity (a
// write by this store or by another process) makes the scan read the file
// again, and every write, move or delete of a job through this store also
// drops what was kept for it (noteRetainedChangeLocked), so a filesystem with
// coarse modification times cannot hide a change made here.
type scannedEnvelope struct {
	size    int64
	modTime time.Time
	entry   RetainedEntry
}

// RetainedScanCounts is what one scan did: the envelope files it listed, the
// ones it opened and read, the ones answered from an earlier read, the ones
// read from their other home because they moved after the listing, and the
// ones that were deleted after it and are left out.
type RetainedScanCounts struct {
	Listed int
	Read   int
	Kept   int
	Moved  int
	Gone   int
	// ArchivedSkipped is how many archived envelopes ScanRetainedHot named without opening.
	ArchivedSkipped int
	// StampMoved is true when some job was written, moved or deleted while the
	// scan ran. It is information for a log line, never a reason to fail or restart.
	StampMoved bool
	// LockHeld is the total time the scan held the jobs-home mutex (kept-entry checks and cache stores; the
	// files themselves are read outside it).
	LockHeld time.Duration
}

func scanKey(folder, id string) string { return folder + "/" + id }

// forgetScannedLocked drops what scans kept for id in both homes.
func (root *rootAuthority) forgetScannedLocked(id string) {
	root.forgetKindReadLocked(id)
	delete(root.scanned, scanKey(Folder, id))
	delete(root.scanned, scanKey(ArchiveFolder, id))
}

// keptScanLocked is the entry kept for folder/id when the file still has the
// identity it had when it was read.
func (root *rootAuthority) keptScanLocked(folder, id string, info fs.FileInfo, kind string) (RetainedEntry, bool) {
	kept, ok := root.scanned[scanKey(folder, id)]
	if !ok || info == nil || kept.size != info.Size() || !kept.modTime.Equal(info.ModTime()) {
		return RetainedEntry{}, false
	}
	if kept.entry.headerOnly && (kind == "" || kept.entry.Job.Kind == kind) {
		return RetainedEntry{}, false // kept without a body, and this scan wants one
	}
	return kept.entry, true
}

// keepScanLocked keeps an entry read from a file whose content alone decided
// it. A placement problem depends on the other home, so it is never kept.
func (root *rootAuthority) keepScanLocked(folder, id string, info fs.FileInfo, entry *RetainedEntry) {
	if info == nil || entry.Problem == RetainedAmbiguous || entry.Problem == RetainedInvalidIdentity {
		return
	}
	if root.scanned == nil {
		root.scanned = make(map[string]scannedEnvelope)
	}
	root.scanReads++
	entry.ReadSeq = root.scanReads
	root.scanned[scanKey(folder, id)] = scannedEnvelope{size: info.Size(), modTime: info.ModTime(), entry: *entry}
}

// pruneScannedLocked drops entries for files a complete listing no longer has.
func (root *rootAuthority) pruneScannedLocked(listed map[string]struct{}) {
	for key := range root.scanned {
		if _, ok := listed[key]; !ok {
			delete(root.scanned, key)
		}
	}
}
