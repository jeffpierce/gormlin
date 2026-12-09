package conversation

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ArtifactTranscript uses a saved coordinate or already-open state. If no
// metadata describes a cold file, retain the last qualified coordinate
// instead of parsing the conversation for export.
func (s *Store) ArtifactTranscript(ctx context.Context, c seam.ConversationCoordinate) (seam.ConversationCoordinate, int64, error) {
	if err := ctx.Err(); err != nil {
		return c, 0, err
	}
	files, _, err := transcriptFilesForAuthority(ctx, s.homes)
	if err != nil {
		return c, 0, err
	}
	id := string(c.ConversationID)
	view, path, info, err := files.artifactTranscriptFile(id)
	if err != nil {
		return c, 0, err
	}
	var facts conversationFacts
	if view == files {
		unlock := files.lockConv(id, "artifact transcript metadata")
		if state := files.openState(id); state != nil {
			var head Head
			head, owner, stateErr := coordinateFromState(id, state)
			if stateErr != nil {
				unlock()
				return c, 0, stateErr
			}
			facts.HeadID, facts.Generation, facts.StandingAgentID = seam.OpaqueID(head.HeadID), int(head.Generation), seam.OpaqueID(owner)
		}
		unlock()
	}
	if facts.StandingAgentID == "" {
		if sum := view.savedSummary(id, info); sum != nil && sum.Head != nil && sum.Owner != nil && sum.Unreadable == "" {
			facts.HeadID, facts.Generation, facts.StandingAgentID = seam.OpaqueID(sum.Head.HeadID), int(sum.Head.Generation), seam.OpaqueID(*sum.Owner)
		} else {
			_, statErr := os.Stat(transcriptSidecarPath(path))
			switch {
			case statErr == nil:
				facts, err = view.conversationFacts(ctx, seam.OpaqueID(id), nil)
				if err != nil {
					return c, 0, err
				}
			case !errors.Is(statErr, os.ErrNotExist):
				return c, 0, statErr
			}
		}
	}
	if facts.StandingAgentID != "" {
		if facts.StandingAgentID != c.StandingAgentID {
			return c, 0, catalogError(seam.CodeRouteUnavailable, "artifact_transcript_owner_changed", "The retained transcript has a different owner.")
		}
		c.HeadID, c.Generation = facts.HeadID, facts.Generation
	}
	return c, info.Size(), nil
}

func (f *TranscriptFiles) artifactTranscriptFile(id string) (*TranscriptFiles, string, os.FileInfo, error) {
	active, _, err := f.path(id)
	if err != nil {
		return nil, "", nil, err
	}
	if info, err := artifactTranscriptStat(active); !errors.Is(err, os.ErrNotExist) {
		return f, active, info, err
	}
	archive, err := f.archivePath(id)
	if err != nil {
		return nil, "", nil, err
	}
	view := &TranscriptFiles{root: f.archiveRoot()}
	for _, path := range []string{archive, archive + gzSuffix} {
		info, err := artifactTranscriptStat(path)
		if !errors.Is(err, os.ErrNotExist) {
			return view, path, info, err
		}
	}
	return nil, "", nil, os.ErrNotExist
}

func artifactTranscriptStat(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("conversation artifact is not a regular transcript file")
	}
	return info, err
}

// ReadArtifactTranscript reads only a display page. Archived gzip is streamed
// and skipped in constant memory to the requested decompressed offset.
func (s *Store) ReadArtifactTranscript(ctx context.Context, id seam.OpaqueID, offset int64) ([]byte, bool, error) {
	if offset < 0 {
		return nil, false, errors.New("negative transcript offset")
	}
	files, _, err := transcriptFilesForAuthority(ctx, s.homes)
	if err != nil {
		return nil, false, err
	}
	unlock := files.lockConv(string(id), "open artifact transcript")
	_, path, _, err := files.artifactTranscriptFile(string(id))
	if err != nil {
		unlock()
		return nil, false, err
	}
	reader, err := openArtifactTranscript(path)
	unlock()
	if err != nil {
		return nil, false, err
	}
	defer reader.Close()
	r := artifactContextReader{ctx, reader}
	if file, ok := reader.(io.Seeker); ok {
		_, err = file.Seek(offset, io.SeekStart)
	} else {
		_, err = io.CopyN(io.Discard, r, offset)
	}
	if err != nil {
		return nil, false, err
	}
	const limit = 32 << 10
	page, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, false, err
	}
	if len(page) <= limit {
		return page, false, nil
	}
	end := limit
	for end > limit-4 && page[end]&0xc0 == 0x80 {
		end--
	}
	return page[:end], true, nil
}

func openArtifactTranscript(path string) (io.ReadCloser, error) {
	file, err := openArtifactTranscriptFile(path)
	if err != nil {
		return nil, err
	}
	if !isGzipPath(path) {
		return file, nil
	}
	decoded, err := gzip.NewReader(file)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &gzipReadCloser{Reader: decoded, file: file}, nil
}

type artifactContextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r artifactContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p)
}

// ArtifactTranscriptLineage follows committed rollovers from the run's
// qualified parent without reading or requalifying from transcript bodies.
func (s *Store) ArtifactTranscriptLineage(ctx context.Context, parent seam.ConversationCoordinate) ([]seam.ConversationCoordinate, error) {
	out := []seam.ConversationCoordinate{parent}
	seen := map[seam.OpaqueID]bool{parent.ConversationID: true}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		command, found, err := joinRolloverCommandFor(ctx, parent.ConversationID)
		if err != nil {
			return nil, err
		}
		if !found {
			return out, nil
		}
		record, err := readContextRollover(ctx, command)
		if err != nil {
			return nil, err
		}
		if record.Phase != "committed" || record.Successor == nil || record.Successor.ConversationID == "" || seen[record.Successor.ConversationID] {
			return out, nil
		}
		parent = *record.Successor
		seen[parent.ConversationID] = true
		out = append(out, parent)
	}
}
