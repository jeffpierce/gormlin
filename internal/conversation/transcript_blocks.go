package conversation

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

// BGZF (SAM v1, section 4.1) is a concatenation of independent gzip
// members. BC holds the compressed size minus one. Leave headroom below
// the 64 KiB member limit even when DEFLATE stores incompressible input.
const archiveBlockBytes = 60 << 10

func gzipTransform(w io.Writer, r io.Reader) (int64, error) {
	raw := make([]byte, archiveBlockBytes)
	var block bytes.Buffer
	z := gzip.NewWriter(&block)
	var total int64
	for {
		n, err := io.ReadFull(r, raw)
		total += int64(n)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return total, err
		}
		if n != 0 {
			block.Reset()
			z.Reset(&block)
			z.Extra = []byte{'B', 'C', 2, 0, 0, 0}
			if _, writeErr := z.Write(raw[:n]); writeErr != nil {
				return total, writeErr
			}
			if closeErr := z.Close(); closeErr != nil {
				return total, closeErr
			}
			if block.Len() > 1<<16 {
				return total, fmt.Errorf("compressed transcript block too large: %d bytes", block.Len())
			}
			binary.LittleEndian.PutUint16(block.Bytes()[16:], uint16(block.Len()-1))
			if _, writeErr := block.WriteTo(w); writeErr != nil {
				return total, writeErr
			}
		}
		if err != nil {
			// Standard empty final member. Ordinary gzip readers see just the JSONL.
			end := [28]byte{31, 139, 8, 4, 0, 0, 0, 0, 0, 255, 6, 0, 'B', 'C', 2, 0, 27, 0, 3}
			n, err = w.Write(end[:])
			if err == nil && n != len(end) {
				err = io.ErrShortWrite
			}
			return total, err
		}
	}
}

// The offsets live only for the open handle. Reading headers and trailers
// skips every compressed body until a caller asks for bytes in that block.
type archiveBlock struct{ stored, plain int64 }
type archiveReader struct {
	file    *os.File
	offsets []archiveBlock // includes the end offset
}

var errSequentialGzip = errors.New("single-stream gzip has no block offsets")

func openArchiveBlocks(file *os.File, size int64) (*archiveReader, int64, error) {
	a := &archiveReader{file: file}
	var stored, plain int64
	var h [18]byte
	var count [4]byte
	for stored < size {
		if _, err := file.ReadAt(h[:], stored); err != nil {
			return nil, 0, fmt.Errorf("archive header at %d: %w", stored, err)
		}
		if !bytes.Equal(h[:4], []byte{31, 139, 8, 4}) || !bytes.Equal(h[10:16], []byte{6, 0, 'B', 'C', 2, 0}) {
			if stored == 0 {
				return nil, 0, errSequentialGzip
			}
			return nil, 0, fmt.Errorf("invalid transcript gzip block at %d", stored)
		}
		span := int64(binary.LittleEndian.Uint16(h[16:])) + 1
		if span < 28 || span > size-stored {
			return nil, 0, fmt.Errorf("transcript gzip block at %d has length %d: %w", stored, span, io.ErrUnexpectedEOF)
		}
		if _, err := file.ReadAt(count[:], stored+span-4); err != nil {
			return nil, 0, err
		}
		n := int64(binary.LittleEndian.Uint32(count[:]))
		if n > 1<<16 {
			return nil, 0, fmt.Errorf("transcript gzip block at %d expands to %d bytes", stored, n)
		}
		a.offsets = append(a.offsets, archiveBlock{stored, plain})
		stored += span
		plain += n
	}
	if size == 0 || len(a.offsets) == 0 || a.offsets[len(a.offsets)-1].plain != plain {
		return nil, 0, fmt.Errorf("missing end of transcript archive: %w", io.ErrUnexpectedEOF)
	}
	a.offsets = append(a.offsets, archiveBlock{stored, plain})
	return a, plain, nil
}

func (a *archiveReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative transcript offset %d", off)
	}
	if len(p) == 0 {
		return 0, nil
	}
	i := sort.Search(len(a.offsets), func(i int) bool { return a.offsets[i].plain > off }) - 1
	buf := make([]byte, 1<<16)
	var z gzip.Reader
	copied := 0
	for ; i+1 < len(a.offsets); i++ {
		left, right := a.offsets[i], a.offsets[i+1]
		if err := z.Reset(io.NewSectionReader(a.file, left.stored, right.stored-left.stored)); err != nil {
			return copied, err
		}
		z.Multistream(false)
		part := buf[:right.plain-left.plain]
		if _, err := io.ReadFull(&z, part); err != nil {
			return copied, err
		}
		// Reading to EOF also checks gzip's CRC and uncompressed size.
		var extra [1]byte
		if n, err := z.Read(extra[:]); err != io.EOF || n != 0 {
			if err == nil {
				err = gzip.ErrChecksum
			}
			return copied, fmt.Errorf("read transcript gzip block at %d: %w", left.stored, err)
		}
		if err := z.Close(); err != nil {
			return copied, err
		}
		n := copy(p[copied:], part[off-left.plain:])
		off += int64(n)
		copied += n
		if copied == len(p) {
			return copied, nil
		}
	}
	return copied, io.EOF
}
