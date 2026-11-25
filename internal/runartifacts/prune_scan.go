package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A transcript copy is named by transcriptName and lives at retained/<digest>/<name> (older copies
// one or more folders deeper). The live-reference name transcript-<id>-live.json never matches.
var transcriptCopyName = regexp.MustCompile(`^transcript-.+-g[0-9]+-.+\.json$`)

// copyFile is one transcript copy under run-artifacts/retained and what its first bytes say.
type copyFile struct {
	path, digest string
	size         int64
	modified     time.Time
	run, conv    seam.OpaqueID
	generation   int
}

func (f *copyFile) key() string { return string(f.run) + "\x00" + string(f.conv) }

func retainedRoot(objectsRoot string) string {
	return filepath.Join(filepath.Dir(objectsRoot), "run-artifacts", "retained")
}

// scanCopies lists the transcript copies under root. Anything it cannot read is logged and counted,
// never skipped silently; an unreadable or foreign file is kept.
func (s *Store) scanCopies(ctx context.Context, root string, report *PruneReport) ([]*copyFile, error) {
	var out []*copyFile
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			report.Failed++
			s.log.Warn("storage prune: folder not read", "module", "storage", "path", path, "cause", walkErr.Error(), "effect", "its transcript copies are left as they are")
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !transcriptCopyName.MatchString(entry.Name()) {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		digest, _, _ := strings.Cut(rel, string(filepath.Separator))
		if relErr != nil || len(digest) != 64 {
			return nil // not under a digest folder: not a copy this package made
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			if !errors.Is(infoErr, os.ErrNotExist) {
				report.Failed++
				s.log.Warn("storage prune: copy not read", "module", "storage", "path", path, "cause", infoErr.Error(), "effect", "left as it is")
			}
			return nil
		}
		report.FilesConsidered++
		report.BytesConsidered += info.Size()
		target, generation, headerErr := readCopyHeader(path)
		if headerErr != nil {
			report.KeptUnreadable++
			s.log.Warn("storage prune: copy header not read", "module", "storage", "path", path, "cause", headerErr.Error(), "effect", "kept; it is not recognised as a transcript copy")
			return nil
		}
		out = append(out, &copyFile{path: path, digest: digest, size: info.Size(), modified: info.ModTime(), run: target.RunID, conv: target.ConversationID, generation: generation})
		return nil
	})
	return out, err
}

var errNotTranscriptCopy = errors.New("the file is not a gormlin.run_artifacts.transcript.v1 export")

// readCopyHeader reads only the start of a copy: its schema, target and generation come before the
// transcript body, so a multi-megabyte file costs one small read.
func readCopyHeader(path string) (seam.RunTranscriptTarget, int, error) {
	var target seam.RunTranscriptTarget
	var schema string
	var generation int
	file, err := os.Open(path)
	if err != nil {
		return target, 0, err
	}
	defer file.Close()
	dec := json.NewDecoder(file)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return target, 0, errNotTranscriptCopy
	}
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return target, 0, err
		}
		key, _ := keyToken.(string)
		switch key {
		case "transcript":
			if schema != transcriptSchema || target.RunID == "" || target.ConversationID == "" {
				return target, 0, errNotTranscriptCopy
			}
			return target, generation, nil
		case "schema":
			err = dec.Decode(&schema)
		case "target":
			err = dec.Decode(&target)
		case "generation":
			err = dec.Decode(&generation)
		default:
			var skip json.RawMessage
			err = dec.Decode(&skip)
		}
		if err != nil {
			return target, 0, err
		}
	}
	return target, 0, errNotTranscriptCopy
}
