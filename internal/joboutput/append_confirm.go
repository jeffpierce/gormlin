package joboutput

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// confirmOutputChunkAt syncs and reads the exact original chunk while its
// caller owns the job's append and placement leases. A missing, torn,
// changed, overlapping or duplicate line remains unknown, never a retry of
// the append or proof that no bytes landed.
func (s *Store) confirmOutputChunkAt(rel string, chunk outputChunk) error {
	path, err := s.files.Path(rel)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), filestore.MaxLineBytes+1)
	scanner.Split(func(data []byte, eof bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if eof && len(data) > 0 {
			return 0, nil, fmt.Errorf("torn output log line")
		}
		return 0, nil, nil
	})
	end := chunk.start + int64(len(chunk.data))
	var previous int64
	found := false
	for scanner.Scan() {
		var line logLine
		if err = decodeLine(scanner.Bytes(), &line); err != nil {
			return err
		}
		if line.Start < previous || line.End <= line.Start || int64(len(line.Data)) != line.End-line.Start || (line.Source != seam.JobStdout && line.Source != seam.JobStderr) {
			return fmt.Errorf("output coverage is inconsistent")
		}
		if line.Start < end && line.End > chunk.start {
			if found || line.Start != chunk.start || line.End != end || line.Source != chunk.source || !bytes.Equal(line.Data, chunk.data) {
				return fmt.Errorf("output attempt differs from retained data")
			}
			found = true
		}
		previous = line.End
	}
	if err = scanner.Err(); err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	current, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !os.SameFile(before, current) || before.Size() != after.Size() || before.Size() != current.Size() || !before.ModTime().Equal(after.ModTime()) || !before.ModTime().Equal(current.ModTime()) {
		return fmt.Errorf("output log changed while confirming the attempt")
	}
	if !found {
		return fmt.Errorf("original output attempt is not confirmed")
	}
	return nil
}

// readbackTimeout bounds the one readback a capture does when its output ends.
const readbackTimeout = 30 * time.Second

// readBackUnconfirmed runs once, in the capture's own worker after its queue
// has drained, never between chunks: it syncs and reads the log for each chunk
// whose append returned an error. It never appends again. Chunks found exactly
// as written become retained; the others stay flagged publication_unconfirmed
// in the coverage. Whatever it finds, it only informs the coverage: it never
// holds the job, the capture or the next job.
func (c *capture) readBackUnconfirmed() {
	c.mu.Lock()
	pending := append([]outputChunk(nil), c.unconfirmed...)
	total := c.unconfirmedTotal
	c.mu.Unlock()
	if total == 0 {
		return
	}
	confirmed, cause := 0, ""
	if len(pending) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), readbackTimeout)
		defer cancel()
		confirmed, cause = c.confirmPending(ctx, pending)
	}
	c.mu.Lock()
	still := total - confirmed
	if still == 0 {
		c.row.unobservedTail = false
		c.row.removeReason(lossUnconfirmed)
	}
	c.mu.Unlock()
	c.store.log.Info("job output readback finished", "job_id", c.target.JobID, "job_attempt_id", c.target.JobAttemptID,
		"chunks_unconfirmed", total, "chunks_confirmed", confirmed, "chunks_still_unconfirmed", still, "cause", cause,
		"effect", "confirmed chunks are retained; the rest stay flagged publication_unconfirmed in the job's output coverage")
}

// confirmPending reads back each pending chunk under the job's append and
// placement leases and returns how many it confirmed and, for the others, why not.
func (c *capture) confirmPending(ctx context.Context, pending []outputChunk) (int, string) {
	s := c.store
	finish, err := s.beginOutputOwner(ctx, c.target)
	if err != nil {
		return 0, err.Error()
	}
	defer finish()
	finishAppend, err := beginOutputAppend(ctx, s.placement.AuthorityID(), c.target)
	if err != nil {
		return 0, err.Error()
	}
	defer finishAppend()
	rel, finishMutation, err := s.placement.BeginSidecarMutation(ctx, string(c.target.JobID), jobfiles.LogExt)
	if err != nil {
		return 0, err.Error()
	}
	defer finishMutation()
	confirmed, cause := 0, ""
	for _, chunk := range pending {
		if err = s.confirmOutputChunkAt(rel, chunk); err != nil {
			cause = err.Error()
			continue
		}
		n := int64(len(chunk.data))
		c.mu.Lock()
		c.row.retainedBytes += n
		c.row.durableThrough = max(c.row.durableThrough, chunk.start+n)
		for i := range c.unconfirmed {
			if c.unconfirmed[i].start == chunk.start {
				c.unconfirmed = append(c.unconfirmed[:i], c.unconfirmed[i+1:]...)
				break
			}
		}
		c.mu.Unlock()
		confirmed++
	}
	return confirmed, cause
}
