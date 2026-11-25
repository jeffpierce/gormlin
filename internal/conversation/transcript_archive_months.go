package conversation

import (
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Archived conversations are kept by month (ruling gormlin:198): transcripts/archive/<YYYY-MM>/gen-<hex>.jsonl.gz,
// with its saved summary in transcripts/archive/<YYYY-MM>/summaries/. The month is the local calendar month of the
// conversation's last activity (its last turn, conversationFacts.UpdatedAt), the same rule and folder name the jobs
// archive uses (jobfiles.MonthOf), so a person can delete a whole month of old chats by hand and the Archived list
// groups by that month. Chats archived before months existed lie flat in transcripts/archive/ until the boot mover
// files them (archive_month_move.go); every reader looks there too.
//
// This file is the one place that names an archived transcript's folder. archiveDirs is every archive folder (for a
// listing, read fresh each time, so a month folder deleted by hand simply is not listed); archiveDirOf is the folder
// that holds one conversation (for a lookup), from an in-process index of which month holds which transcript. The
// index is read from the month folders the first time it is used and kept up to date by every archive, restore,
// delete and move this process makes, and by every listing of the archive. An entry whose file a person deleted by
// hand is a path that does not exist: the lookup finds no archived transcript, as for any conversation that is gone.

// isArchiveRoot reports whether dir is a transcripts/archive folder.
func isArchiveRoot(dir string) bool { return filepath.Base(dir) == archiveFolder }

// isArchiveMonthDir reports whether dir is a month folder of a transcripts/archive folder.
func isArchiveMonthDir(dir string) bool {
	return jobfiles.IsArchiveMonth(filepath.Base(dir)) && isArchiveRoot(filepath.Dir(dir))
}

// archiveRootOf is the transcripts/archive folder dir belongs to: dir itself, or its parent for a month folder.
func archiveRootOf(dir string) string {
	if isArchiveMonthDir(dir) {
		return filepath.Dir(dir)
	}
	return dir
}

// archiveMonthDirs lists the month folders of archiveRoot, oldest first. A folder that cannot be read has none.
func archiveMonthDirs(archiveRoot string) []string {
	entries, err := os.ReadDir(archiveRoot)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && jobfiles.IsArchiveMonth(entry.Name()) {
			dirs = append(dirs, filepath.Join(archiveRoot, entry.Name()))
		}
	}
	sort.Strings(dirs)
	return dirs
}

// archiveDirs is every folder of archiveRoot that holds archived transcripts: the flat one first, then each month.
func archiveDirs(archiveRoot string) []string {
	return append([]string{archiveRoot}, archiveMonthDirs(archiveRoot)...)
}

// transcriptHomes is every folder that holds a retained transcript: the active folder root, then every archive folder.
func transcriptHomes(root string) []string {
	return append([]string{root}, archiveDirs(filepath.Join(root, archiveFolder))...)
}

// transcriptArchiveIndex is which month folder of one archive holds each archived transcript (by plain file name).
type transcriptArchiveIndex struct {
	mu     sync.Mutex
	loaded bool
	where  map[string]string // gen-<hex>.jsonl -> YYYY-MM
}

var transcriptArchiveIndexes sync.Map // summaryBookKey(archive root) -> *transcriptArchiveIndex

func archiveIndexFor(archiveRoot string) *transcriptArchiveIndex {
	value, _ := transcriptArchiveIndexes.LoadOrStore(summaryBookKey(archiveRoot), &transcriptArchiveIndex{where: map[string]string{}})
	return value.(*transcriptArchiveIndex)
}

// loadLocked reads every month folder's names the first time. The caller holds x.mu.
func (x *transcriptArchiveIndex) loadLocked(archiveRoot string) {
	if x.loaded {
		return
	}
	x.loaded = true
	started := time.Now()
	for _, dir := range archiveMonthDirs(archiveRoot) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if plain := archivedPlainName(entry); plain != "" {
				x.where[plain] = filepath.Base(dir)
			}
		}
	}
	if len(x.where) > 0 {
		slog.Default().Debug("conversation archive months read", "module", string(seam.ModuleConversation), "transcripts", len(x.where),
			"elapsed_us", time.Since(started).Microseconds())
	}
}

// archivedPlainName is the plain transcript name an archive folder entry stands for ("" for anything else).
func archivedPlainName(entry os.DirEntry) string {
	name := entry.Name()
	if entry.IsDir() || !strings.HasPrefix(name, "gen-") {
		return ""
	}
	if plain := strings.TrimSuffix(name, gzSuffix); strings.HasSuffix(plain, ".jsonl") {
		return plain
	}
	return ""
}

// archiveDirOf is the folder of archiveRoot that holds conversationID's archived transcript: its month folder when
// one is known, else archiveRoot itself (the old flat place, and where a lookup of a chat never archived looks).
func archiveDirOf(archiveRoot, conversationID string) string {
	x := archiveIndexFor(archiveRoot)
	x.mu.Lock()
	x.loadLocked(archiveRoot)
	month := x.where[transcriptFileName(conversationID)]
	x.mu.Unlock()
	if month == "" {
		return archiveRoot
	}
	return filepath.Join(archiveRoot, month)
}

// noteArchivedMonth records that conversationID's archived transcript is (or is going) in month.
func noteArchivedMonth(archiveRoot, conversationID, month string) {
	x := archiveIndexFor(archiveRoot)
	x.mu.Lock()
	x.loadLocked(archiveRoot)
	x.where[transcriptFileName(conversationID)] = month
	x.mu.Unlock()
}

// forgetArchivedMonth drops conversationID's month once its transcript left the archive (restored or deleted).
func forgetArchivedMonth(archiveRoot, conversationID string) {
	x := archiveIndexFor(archiveRoot)
	x.mu.Lock()
	delete(x.where, transcriptFileName(conversationID))
	x.mu.Unlock()
}

// observeArchived records what a listing of an archive folder found: plainName is in month ("" for the flat folder).
func observeArchived(archiveRoot, plainName, month string) {
	x := archiveIndexFor(archiveRoot)
	x.mu.Lock()
	x.loadLocked(archiveRoot)
	if month == "" {
		delete(x.where, plainName)
	} else {
		x.where[plainName] = month
	}
	x.mu.Unlock()
}

// archiveMonthFor is the month an archive of a conversation last active at lastActivity goes into; fallback (the
// transcript file's own time) when the last activity is not known.
func archiveMonthFor(lastActivity, fallback time.Time) string {
	if lastActivity.IsZero() {
		return jobfiles.MonthOf(fallback)
	}
	return jobfiles.MonthOf(lastActivity)
}

// archivedMonthOf is the month folder an archived conversation lies in now ("" while it is still flat, not yet filed).
func (f *TranscriptFiles) archivedMonthOf(conversationID string) string {
	dir := archiveDirOf(f.archiveRoot(), conversationID)
	if isArchiveMonthDir(dir) {
		return filepath.Base(dir)
	}
	return ""
}
