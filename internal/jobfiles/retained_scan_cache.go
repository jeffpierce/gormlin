package jobfiles

import (
	"io/fs"
	"strings"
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
	kind    string // the kind folder it was listed in
	cost    int64  // what it counts against the bounds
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
	// NotKept is how many entries read were not kept for the next scan because the cache bounds were full.
	NotKept int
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

// The kept entries are bounded by the bodies they hold. Scans that repeat are of one kind each (the goal list,
// the child roster and closeout checks, a conversation's pending command results); every kind's folder may keep
// up to scanKindBytes and all together up to scanCacheBytes, and a single body larger than scanEntryBytes is never
// kept. An entry that does not fit is simply read again by the next scan (counts.NotKept). Before the kind
// folders a scan of any kind read every job, and this cache held all their bodies (214 MB live heap).
const (
	scanCacheBytes = 64 << 20
	scanKindBytes  = 24 << 20
	scanEntryBytes = 4 << 20
	scanEntryCost  = 512 // the map entry and envelope fields besides the body
)

func scanCost(entry *RetainedEntry) int64 { return int64(len(entry.Job.Body)) + scanEntryCost }

// dropScannedLocked forgets one kept entry and what it counted against the bounds.
func (root *rootAuthority) dropScannedLocked(key string) {
	kept, ok := root.scanned[key]
	if !ok {
		return
	}
	delete(root.scanned, key)
	root.scannedBytes -= kept.cost
	root.scannedKindBytes[kept.kind] -= kept.cost
}

// forgetScannedLocked drops what scans kept for id in both of its kind's folders.
func (root *rootAuthority) forgetScannedLocked(id, kind string) {
	root.dropScannedLocked(scanKey(KindFolder(kind), id))
	root.dropScannedLocked(scanKey(KindArchiveFolder(kind), id))
}

// scanCacheSizeLocked is how many entries are kept and the bytes they count.
func (root *rootAuthority) scanCacheSizeLocked() (int, int64) {
	return len(root.scanned), root.scannedBytes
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

// keepScanLocked keeps an entry read from a file whose content alone decided it, within the bounds; false when
// it was not kept. A placement problem depends on the other home, so it is never kept.
func (root *rootAuthority) keepScanLocked(folder, id string, info fs.FileInfo, entry *RetainedEntry) bool {
	if info == nil || entry.Problem == RetainedAmbiguous || entry.Problem == RetainedInvalidIdentity {
		return true // not a cacheable read at all; not counted as left out
	}
	key, kind, cost := scanKey(folder, id), homeKind(folder), scanCost(entry)
	root.dropScannedLocked(key)
	if root.scanned == nil {
		root.scanned = make(map[string]scannedEnvelope)
		root.scannedKindBytes = make(map[string]int64)
	}
	if cost > scanEntryBytes || root.scannedKindBytes[kind]+cost > scanKindBytes || root.scannedBytes+cost > scanCacheBytes {
		return false
	}
	root.scanReads++
	entry.ReadSeq = root.scanReads
	root.scanned[key] = scannedEnvelope{size: info.Size(), modTime: info.ModTime(), entry: *entry, kind: kind, cost: cost}
	root.scannedBytes += cost
	root.scannedKindBytes[kind] += cost
	return true
}

// pruneScannedLocked drops entries for files of the folders a complete listing read (homes) that it no longer has.
func (root *rootAuthority) pruneScannedLocked(listed map[string]struct{}, homes []string) {
	read := make(map[string]bool, len(homes))
	for _, home := range homes {
		read[home] = true
	}
	for key := range root.scanned {
		if _, ok := listed[key]; !ok && read[key[:strings.LastIndexByte(key, '/')]] {
			root.dropScannedLocked(key)
		}
	}
}
