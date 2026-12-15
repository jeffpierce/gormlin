package conversation

import (
	"bytes"
	"errors"
	"io"
)

func transcriptReadAtError(n, want int, err error) error {
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if n != want {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// A cursor owns only the unfinished line across a block boundary. Keep its
// fragments newest first and join them once, even for a many-megabyte message.
type transcriptCursor struct {
	file   *transcriptRange
	pos    int64
	trim   bool
	pieces [][]byte
}

func (file *transcriptRange) backward(before int64) *transcriptCursor {
	if before <= 0 || before > file.size {
		before = file.size
	}
	return &transcriptCursor{file: file, pos: before, trim: true}
}

// step visits complete lines from one block, newest first. pos is the
// upper bound of the next block. Absolute offsets survive archive and restore.
func (c *transcriptCursor) step(block int64, stats *transcriptScanStats, visit func([]byte, int64) bool) (bool, error) {
	start := max(c.pos-block, 0)
	buf := make([]byte, c.pos-start)
	n, err := c.file.ReadAt(buf, start)
	stats.chunks++
	stats.bytes += int64(n)
	if err = transcriptReadAtError(n, len(buf), err); err != nil {
		return false, err
	}
	c.pos = start
	end := len(buf)
	if c.trim {
		last := bytes.LastIndexByte(buf, '\n')
		if last != end-1 {
			stats.tornTailIgnored = true
		}
		if last < 0 {
			return true, nil
		}
		end = last
		c.trim = false
	}
	for {
		i := bytes.LastIndexByte(buf[:end], '\n')
		if i < 0 && start > 0 {
			if end > 0 {
				c.pieces = append(c.pieces, buf[:end])
			}
			return true, nil
		}
		raw := buf[i+1 : end]
		if len(c.pieces) > 0 {
			total := len(raw)
			for _, p := range c.pieces {
				total += len(p)
			}
			line := make([]byte, len(raw), total)
			copy(line, raw)
			for j := len(c.pieces) - 1; j >= 0; j-- {
				line = append(line, c.pieces[j]...)
			}
			raw = line
			c.pieces = nil
		}
		if len(raw) > 0 && !visit(raw, start+int64(i+1)) {
			return false, nil
		}
		if i < 0 {
			return true, nil
		}
		end = i
	}
}
