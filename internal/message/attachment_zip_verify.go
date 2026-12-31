package message

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"unicode/utf8"
)

// readZipPreviewEntry keeps only a display prefix, but validates all text and
// reads through EOF (which triggers archive/zip's CRC check) before returning it.
// Binary bytes also count against the shared decompression budget.
func readZipPreviewEntry(ctx context.Context, f *zip.File, budget int64) (prefix []byte, count int64, text, complete bool, err error) {
	rc, err := f.Open()
	if err != nil {
		return nil, 0, false, false, fmt.Errorf("open: %w", err)
	}
	defer func() {
		if closeErr := rc.Close(); closeErr != nil && err == nil {
			prefix, text, complete, err = nil, false, false, fmt.Errorf("close: %w", closeErr)
		}
	}()
	r := &zipContextReader{ctx: ctx, src: rc}
	// archive/zip skips comparison when a descriptor-free entry declares
	// CRC zero. Check that case ourselves without rereading the member.
	if f.CRC32 == 0 && f.Flags&8 == 0 {
		sum := crc32.NewIEEE()
		r.src = io.TeeReader(rc, sum)
		defer func() {
			if complete && sum.Sum32() != f.CRC32 {
				prefix, text, complete, err = nil, false, false, zip.ErrChecksum
			}
		}()
	}
	var buf [8192]byte
	var carry []byte
	text = true
	for {
		if err := ctx.Err(); err != nil {
			return nil, count, false, false, err
		}
		remaining := budget - count
		if remaining <= 0 {
			_, probeErr := r.Read(buf[:0])
			if probeErr == io.EOF {
				return prefix, count, text && len(carry) == 0, true, nil
			}
			if probeErr != nil {
				return nil, count, false, false, fmt.Errorf("read: %w", probeErr)
			}
			return nil, count, false, false, nil
		}
		size := int64(len(buf))
		if size > remaining {
			size = remaining
		}
		n, readErr := r.Read(buf[:int(size)])
		count += int64(n)
		part := buf[:n]
		if len(prefix) < zipPreviewMaxEntryBytes {
			take := zipPreviewMaxEntryBytes - len(prefix)
			if take > n {
				take = n
			}
			prefix = append(prefix, part[:take]...)
		}
		if bytes.IndexByte(part, 0) >= 0 {
			text = false
		}
		// Carry only an incomplete trailing rune across chunks.
		scan := append(carry, part...)
		carry = nil
		for len(scan) > 0 {
			if !utf8.FullRune(scan) {
				carry = append(carry, scan...)
				break
			}
			r, width := utf8.DecodeRune(scan)
			if r == utf8.RuneError && width == 1 {
				text = false
				break
			}
			scan = scan[width:]
		}
		if readErr != nil && readErr != io.EOF {
			return nil, count, false, false, fmt.Errorf("read: %w", readErr)
		}

		if readErr == io.EOF {
			if len(carry) != 0 {
				return nil, count, false, true, nil
			}
			return prefix, count, text, true, nil
		}
		if n == 0 {
			return nil, count, false, false, fmt.Errorf("read: %w", io.ErrNoProgress)
		}
	}
}
