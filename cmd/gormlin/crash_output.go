package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/assets"
)

// The Go runtime writes an unrecovered panic or a fatal error (a concurrent
// map write, an out-of-memory throw) to stderr and exits with code 2. A
// Finder, Dock or Explorer launch discards stderr, and the exit raises no
// signal, so no OS crash report exists either: the window simply vanishes.
// crash-output.txt is the durable copy. debug.SetCrashOutput duplicates the
// runtime's fatal output into it; the next launch harvests anything written
// after the header, archives it, and reports it as a WARN receipt that also
// reaches Admin > Diagnostics.
const (
	crashOutputName     = "crash-output.txt"
	crashArchivePrefix  = "crash-"
	crashArchiveKeep    = 5
	crashHeaderPrefix   = "# gormlin crash output"
	crashHarvestMaxRead = 256 << 10
)

// armCrashOutput runs once per window boot, after the single-instance claim,
// so no other process for this data root owns the file. Headless launches
// share the root with a possibly running window and do not arm it.
func armCrashOutput(log *slog.Logger, logsDir, sessionID string, owner bool) {
	path := filepath.Join(logsDir, crashOutputName)
	if !owner {
		log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "crash-output",
			"armed", false, "reason", "headless_launch_does_not_own_profile", "path", path)
		return
	}
	if !harvestCrashOutput(log, logsDir, path) {
		// The previous crash could be neither archived nor copied, and the WARN
		// above cites this file: truncating it would destroy that evidence.
		log.Warn("crash output unavailable", "module", "cli", "receipt", true, "stage", "crash-output",
			"path", path, "cause", "previous_crash_output_kept_unarchived",
			"effect", "a Go runtime crash in this session is recorded only on stderr")
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		log.Warn("crash output unavailable", "module", "cli", "receipt", true, "stage", "crash-output",
			"path", path, "cause", err.Error(),
			"effect", "a Go runtime crash in this session is recorded only on stderr")
		return
	}
	defer file.Close()
	header := fmt.Sprintf("%s session_id=%s pid=%d version=%s started=%s\n", crashHeaderPrefix,
		sessionID, os.Getpid(), assets.BuildVersion, time.Now().UTC().Format(time.RFC3339Nano))
	if _, err = io.WriteString(file, header); err == nil {
		err = debug.SetCrashOutput(file, debug.CrashOptions{})
	}
	if err != nil {
		log.Warn("crash output unavailable", "module", "cli", "receipt", true, "stage", "crash-output",
			"path", path, "cause", err.Error(),
			"effect", "a Go runtime crash in this session is recorded only on stderr")
		return
	}
	// Every goroutine, not only the one that failed: the cause of a fatal
	// map write or deadlock is usually the other goroutine.
	debug.SetTraceback("all")
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "crash-output",
		"armed", true, "path", path, "traceback", "all")
}

// harvestCrashOutput reports and archives a previous process's runtime crash.
// A header-only file is the normal case: that process wrote nothing fatal. It
// returns false only when crash-output.txt still holds the only copy of a
// reported crash, so the caller must not truncate it.
func harvestCrashOutput(log *slog.Logger, logsDir, path string) bool {
	data, err := readCrashHead(path, crashHarvestMaxRead)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		log.Warn("previous crash output unreadable", "module", "cli", "receipt", true,
			"path", path, "cause", err.Error())
		return true
	}
	summary := summarizeCrashOutput(string(data))
	if !summary.crashed {
		return true
	}
	archived := filepath.Join(logsDir, crashArchivePrefix+time.Now().UTC().Format("20060102-150405")+
		"-"+shortID(summary.sessionID)+".txt")
	kept := true
	if err = os.Rename(path, archived); err != nil {
		// Windows refuses a rename while another process (an editor, a
		// scanner) has the file open; a copy usually still works.
		copyErr := copyCrashFile(path, archived)
		log.Warn("previous crash output could not be archived by rename", "module", "cli", "receipt", true,
			"path", path, "archive", archived, "cause", err.Error(), "copied", copyErr == nil,
			"copy_cause", errorText(copyErr))
		if copyErr != nil {
			archived, kept = path, false
		}
	}
	pruneCrashArchives(log, logsDir)
	log.Warn("previous session crashed", "module", "cli", "receipt", true,
		"cause", "go_runtime_"+summary.kind, "crash_kind", summary.kind,
		"crash_message", summary.message, "crash_goroutine", summary.goroutine,
		"crash_frame", summary.frame, "crash_location", summary.location,
		"previous_session_id", summary.sessionID, "previous_pid", summary.pid,
		"previous_version", summary.version, "previous_started", summary.started,
		"crash_file", archived, "crash_bytes", strconv.Itoa(summary.bytes))
	return kept
}

// copyCrashFile copies the whole file, not only the harvested head, so a
// large traceback=all dump survives intact. A partial copy is removed.
func copyCrashFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(to)
	}
	return err
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func readCrashHead(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit))
}

func shortID(id string) string {
	if id == "" {
		return "unavailable"
	}
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// pruneCrashArchives keeps the newest crashArchiveKeep archives. Names carry
// a UTC stamp, so lexical order is age order.
func pruneCrashArchives(log *slog.Logger, logsDir string) {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		log.Warn("crash archive prune failed", "module", "cli", "path", logsDir, "cause", err.Error(),
			"effect", "older crash archives are kept until a later boot can list the logs directory")
		return
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasPrefix(name, crashArchivePrefix) && strings.HasSuffix(name, ".txt") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for len(names) > crashArchiveKeep {
		old := filepath.Join(logsDir, names[0])
		if err := os.Remove(old); err != nil {
			log.Warn("crash archive prune failed", "module", "cli", "path", old, "cause", err.Error())
		}
		names = names[1:]
	}
}
