package palace

// journal_frame_kind_scan.go - answers "does this journal hold a state frame
// kind?" (store_close_checkpoint.go) without gob-decoding every frame.
//
// The on-disk frame is unchanged: length, SHA-256 of the length, a gob
// payload, SHA-256 of the payload. The kind (journalFrame.Action) lives
// inside the gob payload, but gob writes a struct's fields in order, so a
// frame's Sequence, Database, Action and Memory.ID are the first bytes of the
// payload's one value message, behind the type-definition messages, which are
// skipped by their length prefix. probeFrame reads just those.
//
// The scan reports exactly what parseJournal reports. Every check parseJournal
// makes on the framing (header, length digest, length bounds, torn tail,
// payload checksum, sequence overflow) is made here with the same error text
// and byte offset. A frame whose body the probe cannot vouch for (any state
// kind, a sequence or database mismatch, an unknown action, an unexpected
// layout) is handed whole to parseJournal as a one-frame journal, so its
// verdict and error are parseJournal's. The one thing a legacy save or delete
// frame is not given is a full decode: the fields after Memory.ID are covered
// by the payload's SHA-256 only.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// journalKindScan is what a scan did, for the log and the O(frames) test.
// PayloadBytes were read and checksummed; ProbedBytes were interpreted as gob
// by the prefix reader; DecodedBytes went to the full gob decoder.
type journalKindScan struct {
	Frames, StateFrames                     int
	PayloadBytes, ProbedBytes, DecodedBytes int64
}

// scanJournalStateFrames reads a whole journal from r and counts its frames
// and its state frames; the error is the one parseJournal returns for the
// same bytes. A torn tail ends the scan without error, as in parseJournal.
func scanJournalStateFrames(r io.Reader) (journalKindScan, error) {
	var st journalKindScan
	br := bufio.NewReaderSize(r, 1<<20)
	h, pos, err := readScanHeader(br)
	if err != nil {
		return st, err
	}
	if more(br) && h.BaseSequence == ^uint64(0) {
		return st, errors.New("palace: journal sequence overflow")
	}
	next := h.BaseSequence + 1
	var head [4 + sha256.Size]byte
	var buf []byte
	for {
		start := pos
		if n, err := io.ReadFull(br, head[:]); err != nil {
			if n == 0 && err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
				return st, nil // the end, or a torn frame header
			}
			return st, err
		}
		lengthDigest := sha256.Sum256(head[:4])
		if !bytes.Equal(lengthDigest[:], head[4:]) {
			return st, fmt.Errorf("palace: journal frame header checksum mismatch at byte %d", start)
		}
		n := int(binary.BigEndian.Uint32(head[:4]))
		if n < 1 || n > 64<<20 {
			return st, errors.New("palace: journal frame length is invalid")
		}
		if cap(buf) < n+sha256.Size {
			buf = make([]byte, n+sha256.Size)
		}
		if _, err := io.ReadFull(br, buf[:n+sha256.Size]); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) || err == io.EOF {
				return st, nil // a torn payload
			}
			return st, err
		}
		payload := buf[:n]
		if want := sha256.Sum256(payload); !bytes.Equal(want[:], buf[n:n+sha256.Size]) {
			return st, fmt.Errorf("palace: journal checksum mismatch at byte %d", start)
		}
		pos += len(head) + n + sha256.Size
		st.PayloadBytes += int64(n)
		p, probed, ok := probeFrame(payload)
		st.ProbedBytes += int64(probed)
		kind := p.action
		if !ok || kind != "save" && kind != "delete" || p.seq != next || p.database != h.Database || p.memoryID <= 0 {
			if kind, err = fullFrameAction(h, next, head[:], buf[:n+sha256.Size]); err != nil {
				return st, err
			}
			st.DecodedBytes += int64(n)
		}
		st.Frames++
		if isStateFrame(kind) {
			st.StateFrames++
		}
		if next == ^uint64(0) && more(br) {
			return st, errors.New("palace: journal sequence overflow")
		}
		next++
	}
}

func more(br *bufio.Reader) bool { _, err := br.Peek(1); return err == nil }

// readScanHeader reads the header the way decodeJournalHeader wants it, and
// hands decodeJournalHeader whatever was there, so a short, foreign or corrupt
// header fails with its error.
func readScanHeader(br *bufio.Reader) (journalHeader, int, error) {
	prefix := make([]byte, len(journalMagic)+4)
	k, err := io.ReadFull(br, prefix)
	if err != nil && err != io.EOF && !errors.Is(err, io.ErrUnexpectedEOF) {
		return journalHeader{}, 0, err
	}
	raw := prefix[:k]
	if k == len(prefix) && bytes.Equal(prefix[:len(journalMagic)], journalMagic) {
		if n := int(binary.BigEndian.Uint32(prefix[len(journalMagic):])); n >= 1 && n <= 1<<20 {
			rest := make([]byte, n+sha256.Size)
			k2, err := io.ReadFull(br, rest)
			if err != nil && err != io.EOF && !errors.Is(err, io.ErrUnexpectedEOF) {
				return journalHeader{}, 0, err
			}
			raw = append(raw, rest[:k2]...)
		}
	}
	return decodeJournalHeader(raw)
}

// fullFrameAction runs parseJournal on this one frame (its length header, then
// payload and checksum in tail), under a header whose base sequence makes the
// frame the next one, and returns the frame's action.
func fullFrameAction(h journalHeader, next uint64, head, tail []byte) (string, error) {
	h.BaseSequence = next - 1
	one, err := encodeJournalHeader(h)
	if err != nil {
		return "", err
	}
	one = append(append(one, head...), tail...)
	_, frames, _, _, err := parseJournal(one)
	if err != nil {
		return "", err
	}
	if len(frames) != 1 {
		return "", errors.New("palace: journal frame scan lost a frame")
	}
	return frames[0].Action, nil
}

// frameProbe is the head of a frame's value message.
type frameProbe struct {
	seq              uint64
	database, action string
	memoryID         int64
}

// gobReader reads gob's wire primitives; bad is set on any overrun.
type gobReader struct {
	b   []byte
	i   int
	bad bool
}

func (g *gobReader) uint() uint64 {
	if g.i >= len(g.b) {
		g.bad = true
		return 0
	}
	x := g.b[g.i]
	g.i++
	if x < 0x80 {
		return uint64(x)
	}
	n := -int(int8(x))
	if n < 1 || n > 8 || g.i+n > len(g.b) {
		g.bad = true
		return 0
	}
	var v uint64
	for _, c := range g.b[g.i : g.i+n] {
		v = v<<8 | uint64(c)
	}
	g.i += n
	return v
}

func (g *gobReader) int() int64 {
	u := g.uint()
	if u&1 != 0 {
		return ^int64(u >> 1)
	}
	return int64(u >> 1)
}

func (g *gobReader) str() string {
	n := g.uint()
	if g.bad || n > uint64(len(g.b)-g.i) {
		g.bad = true
		return ""
	}
	s := string(g.b[g.i : g.i+int(n)])
	g.i += int(n)
	return s
}

// probeFrame reads Sequence, Database, Action and Memory.ID from a frame's gob
// payload, which is type-definition messages (negative type id) then exactly
// one value message. ok is false for anything else (a layout this reader does
// not know, a missing field, bytes after the value message), and the caller
// then decodes the frame in full. probed is how many bytes it interpreted.
func probeFrame(payload []byte) (p frameProbe, probed int, ok bool) {
	g := &gobReader{b: payload}
	for g.i < len(payload) {
		at := g.i
		size := g.uint()
		if g.bad || size < 1 || size > uint64(len(payload)-g.i) {
			return p, g.i, false
		}
		start, end := g.i, g.i+int(size)
		id := g.int()
		probed += g.i - at
		if g.bad {
			return p, probed, false
		}
		if id < 0 {
			g.i = end // a type definition: skipped by its length
			continue
		}
		if end != len(payload) {
			return p, probed, false
		}
		// fields: each is a delta from the last field number, then its value;
		// Sequence 0, Database 1, Action 2, Memory 3 (whose first field is ID 0).
		v := &gobReader{b: payload[start:end], i: g.i - start}
		v0 := v.i
		done := func(ok bool) (frameProbe, int, bool) { return p, probed + v.i - v0, ok && !v.bad }
		if v.uint() != 1 {
			return done(false)
		}
		p.seq = v.uint()
		if v.uint() != 1 {
			return done(false)
		}
		p.database = v.str()
		if v.uint() != 1 {
			return done(false)
		}
		p.action = v.str()
		if v.uint() != 1 || v.uint() != 1 {
			return done(false)
		}
		p.memoryID = v.int()
		return done(true)
	}
	return p, probed, false
}
