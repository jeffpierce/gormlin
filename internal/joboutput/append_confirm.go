package joboutput

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"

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

// reconcileUncertain retries only sync/readback of the original chunk. It
// never appends again and never treats an unchanged prefix as proof of loss.
func (c *capture) reconcileUncertain(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	if c.uncertain == nil {
		c.mu.Unlock()
		return nil
	}
	chunk := *c.uncertain
	chunk.data = append([]byte(nil), chunk.data...)
	c.mu.Unlock()
	s := c.store
	finish, err := s.beginOutputOwner(ctx, c.target)
	if err != nil {
		return fmt.Errorf("%w: %v", errOutputUnconfirmed, err)
	}
	defer finish()
	finishAppend, err := beginOutputAppend(ctx, s.placement.AuthorityID(), c.target)
	if err != nil {
		return fmt.Errorf("%w: %v", errOutputUnconfirmed, err)
	}
	defer finishAppend()
	rel, finishMutation, err := s.placement.BeginSidecarMutation(ctx, string(c.target.JobID), jobfiles.LogExt)
	if err != nil {
		return fmt.Errorf("%w: %v", errOutputUnconfirmed, err)
	}
	defer finishMutation()
	if _, err = s.jobs.Get(ctx, c.target); err != nil {
		return fmt.Errorf("%w: %v", errOutputUnconfirmed, err)
	}
	if err = s.confirmOutputChunkAt(rel, chunk); err != nil {
		return fmt.Errorf("%w: %v", errOutputUnconfirmed, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uncertain == nil || c.uncertain.start != chunk.start || c.uncertain.source != chunk.source || !bytes.Equal(c.uncertain.data, chunk.data) {
		return fmt.Errorf("%w: output attempt changed", errOutputUnconfirmed)
	}
	c.clearAttemptLocked()
	c.row.retainedBytes += int64(len(chunk.data))
	c.row.durableThrough = max(c.row.durableThrough, chunk.start+int64(len(chunk.data)))
	if c.row.closed {
		if !c.finishDrain || c.observedThrough > c.row.durableThrough {
			c.row.unobservedTail = true
			c.row.addReason(lossUnobservedTail)
		} else if !c.row.unobservedTail {
			c.row.removeReason(lossUnobservedTail)
		}
		c.finishCoverage = c.row.coverage()
	}
	return nil
}
