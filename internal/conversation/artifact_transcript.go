package conversation

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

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
	defer files.lockConv(id, "artifact transcript metadata")()
	view, _, info, err := files.artifactTranscriptFile(id)
	if err != nil {
		return c, 0, err
	}
	var head Head
	var owner string
	if state := files.openState(id); view == files && state != nil {
		head, owner, err = coordinateFromState(id, state)
		if err != nil {
			return c, 0, err
		}
	} else if sum := view.savedSummary(id, info); sum != nil && sum.Head != nil && sum.Owner != nil && sum.Unreadable == "" {
		head, owner = *sum.Head, *sum.Owner
	}
	if owner != "" {
		if owner != string(c.StandingAgentID) {
			return c, 0, catalogError(seam.CodeRouteUnavailable, "artifact_transcript_owner_changed", "The retained transcript has a different owner.")
		}
		c.HeadID, c.Generation = seam.OpaqueID(head.HeadID), int(head.Generation)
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

// ReadArtifactTranscript returns a UTF-8 display page at an uncompressed
// byte offset, including after a conversation has been archived.
func (s *Store) ReadArtifactTranscript(ctx context.Context, id seam.OpaqueID, offset int64) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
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
	reader, err := openTranscriptBody(strings.TrimSuffix(path, gzSuffix))
	unlock()
	if err != nil {
		return nil, false, err
	}
	defer reader.Close()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	const limit = 32 << 10
	page := make([]byte, limit+1)
	n, err := reader.ReadAt(page, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	page = page[:n]
	if len(page) <= limit {
		return page, false, nil
	}
	end := limit
	for end > limit-4 && page[end]&0xc0 == 0x80 {
		end--
	}
	return page[:end], true, nil
}
