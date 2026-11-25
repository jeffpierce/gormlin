package storagesweep

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Sizes measures the Storage page's areas from the data root: job files and output logs in jobs/<kind>/,
// transcripts in transcripts/, and the archive (jobs/archive/<kind>/ and the transcripts' compressed archive).
// The temporary expanded copies of archived transcripts (transcripts/archive/expanded/, made when a reader needs a
// seekable file and removed again later) are reported on their own and not counted in the archive. It reads
// directory entries only, and stops with ctx.
func (s *Sweeper) Sizes(ctx context.Context) (seam.StorageSizesReply, error) {
	started := time.Now()
	root := s.cfg.Files.Root()
	var out seam.StorageSizesReply
	jobsDir := filepath.Join(root, filepath.FromSlash(jobfiles.Folder))
	transcriptsDir := filepath.Join(root, "transcripts")
	jobsArchive := filepath.Join(root, filepath.FromSlash(jobfiles.ArchiveFolder))
	transcriptsArchive := filepath.Join(transcriptsDir, "archive")
	err := walkSizes(ctx, jobsDir, func(path string, size int64) {
		switch {
		case path == jobsArchive || strings.HasPrefix(path, jobsArchive+string(filepath.Separator)):
			add(&out.Archive, size)
		case strings.HasSuffix(path, jobfiles.LogExt):
			add(&out.JobLogs, size)
		default:
			add(&out.JobEnvelopes, size)
		}
	})
	if err != nil {
		return out, err
	}
	err = walkSizes(ctx, transcriptsDir, func(path string, size int64) {
		switch {
		case strings.HasPrefix(path, filepath.Join(transcriptsArchive, "expanded")+string(filepath.Separator)):
			add(&out.ArchiveExpandedTemp, size)
		case strings.HasPrefix(path, transcriptsArchive+string(filepath.Separator)):
			add(&out.Archive, size)
		default:
			add(&out.Transcripts, size)
		}
	})
	out.ElapsedMS = time.Since(started).Milliseconds()
	return out, err
}

func add(area *seam.StorageAreaSize, size int64) {
	area.Bytes += size
	area.Files++
}

// walkSizes calls visit with every file under dir. A folder that is not there is empty, not an error.
func walkSizes(ctx context.Context, dir string, visit func(path string, size int64)) error {
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			if os.IsNotExist(infoErr) {
				return nil // renamed or deleted while we walked
			}
			return infoErr
		}
		visit(path, info.Size())
		return nil
	})
	if err != nil && os.IsNotExist(err) {
		return nil
	}
	return err
}
