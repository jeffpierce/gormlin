package palace

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
)

const (
	similarityIndexSize = int64(32)
	similarityRowSize   = int64(40)
)

// similarityBacking is private, disposable derived data. The owner holds a
// lease while reading and removes its directory only after closing the files.
type similarityBacking struct {
	index, rows                          *os.File
	count, rowBytes                      int64
	lastID                               int64
	finalized, failed, requireReciprocal bool
}

func similarityCreateBackingIn(ctx context.Context, directory string) (*similarityBacking, error) {
	if err := memoryContext(ctx); err != nil {
		return nil, err
	}
	index, err := os.OpenFile(filepath.Join(directory, "index"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	rows, err := os.OpenFile(filepath.Join(directory, "rows"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = index.Close()
		return nil, err
	}
	return &similarityBacking{index: index, rows: rows}, nil
}

func (b *similarityBacking) close() error {
	if b == nil {
		return nil
	}
	var indexErr, rowsErr error
	if b.index != nil {
		indexErr = b.index.Close()
		b.index = nil
	}
	if b.rows != nil {
		rowsErr = b.rows.Close()
		b.rows = nil
	}
	return errors.Join(indexErr, rowsErr)
}

type similarityDiskIndex struct {
	id       int64
	offset   int64
	count    uint32
	archived bool
}

func similarityWriteAt(f *os.File, data []byte, offset int64) error {
	n, err := f.WriteAt(data, offset)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}

func similarityReadAt(f *os.File, data []byte, offset int64) error {
	n, err := f.ReadAt(data, offset)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// Bind each checksum to its fixed position as well as all encoded bytes.
func similarityBackingCRC(data []byte, offset int64) uint32 {
	var position [8]byte
	binary.LittleEndian.PutUint64(position[:], uint64(offset))
	checksum := crc32.Update(0, crc32.IEEETable, position[:])
	return crc32.Update(checksum, crc32.IEEETable, data)
}

func (b *similarityBacking) append(ctx context.Context, sourceID int64, sourceArchived bool, records []SimilarityRecord, archived map[int64]bool) (err error) {
	if b == nil || b.failed || b.finalized || b.index == nil || b.rows == nil {
		return errors.New("similarity backing is not writable")
	}
	defer func() {
		if err != nil {
			b.failed = true
		}
	}()
	if err = memoryContext(ctx); err != nil {
		return err
	}
	if sourceID <= 0 || (b.count > 0 && sourceID <= b.lastID) {
		return errors.New("similarity backing sources are not in ascending order")
	}
	if uint64(len(records)) > math.MaxUint32 || b.count > math.MaxInt64/similarityIndexSize-1 || int64(len(records)) > (math.MaxInt64-b.rowBytes)/similarityRowSize {
		return errors.New("similarity backing is too large")
	}
	start := b.rowBytes
	var data [similarityRowSize]byte
	for _, record := range records {
		if err = memoryContext(ctx); err != nil {
			return err
		}
		isArchived, ok := archived[record.Target]
		if !ok || record.Target <= 0 || record.Rank <= 0 {
			return errors.New("similarity backing row is incomplete")
		}
		data = [similarityRowSize]byte{}
		binary.LittleEndian.PutUint64(data[0:8], uint64(record.Target))
		binary.LittleEndian.PutUint64(data[8:16], math.Float64bits(record.Score))
		binary.LittleEndian.PutUint64(data[16:24], math.Float64bits(record.Margin))
		binary.LittleEndian.PutUint64(data[24:32], uint64(record.Rank))
		if isArchived {
			data[32] = 1
		}
		binary.LittleEndian.PutUint32(data[36:40], similarityBackingCRC(data[:36], b.rowBytes))
		if err = similarityWriteAt(b.rows, data[:], b.rowBytes); err != nil {
			return err
		}
		b.rowBytes += similarityRowSize
	}
	var entry [similarityIndexSize]byte
	binary.LittleEndian.PutUint64(entry[0:8], uint64(sourceID))
	binary.LittleEndian.PutUint64(entry[8:16], uint64(start))
	binary.LittleEndian.PutUint32(entry[16:20], uint32(len(records)))
	if sourceArchived {
		entry[20] = 1
	}
	binary.LittleEndian.PutUint32(entry[28:32], similarityBackingCRC(entry[:28], b.count*similarityIndexSize))
	if err = similarityWriteAt(b.index, entry[:], b.count*similarityIndexSize); err != nil {
		return err
	}
	b.count++
	b.lastID = sourceID
	return nil
}

func (b *similarityBacking) indexAt(n int64) (similarityDiskIndex, error) {
	if n < 0 || n >= b.count {
		return similarityDiskIndex{}, errors.New("similarity backing index out of range")
	}
	var data [similarityIndexSize]byte
	if err := similarityReadAt(b.index, data[:], n*similarityIndexSize); err != nil {
		return similarityDiskIndex{}, err
	}
	if binary.LittleEndian.Uint32(data[28:32]) != similarityBackingCRC(data[:28], n*similarityIndexSize) {
		return similarityDiskIndex{}, errors.New("similarity backing index checksum mismatch")
	}
	entry := similarityDiskIndex{id: int64(binary.LittleEndian.Uint64(data[0:8])), offset: int64(binary.LittleEndian.Uint64(data[8:16])), count: binary.LittleEndian.Uint32(data[16:20]), archived: data[20] == 1}
	if entry.id <= 0 || entry.offset < 0 || entry.offset > b.rowBytes || int64(entry.count) > (b.rowBytes-entry.offset)/similarityRowSize || data[20] > 1 {
		return similarityDiskIndex{}, errors.New("similarity backing index is invalid")
	}
	return entry, nil
}

func (b *similarityBacking) lookup(ctx context.Context, id int64) (similarityDiskIndex, bool, error) {
	if err := memoryContext(ctx); err != nil {
		return similarityDiskIndex{}, false, err
	}
	lo, hi := int64(0), b.count
	for lo < hi {
		if err := memoryContext(ctx); err != nil {
			return similarityDiskIndex{}, false, err
		}
		mid := lo + (hi-lo)/2
		entry, err := b.indexAt(mid)
		if err != nil {
			return similarityDiskIndex{}, false, err
		}
		if entry.id < id {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo == b.count {
		return similarityDiskIndex{}, false, nil
	}
	entry, err := b.indexAt(lo)
	if err != nil {
		return similarityDiskIndex{}, false, err
	}
	if err = memoryContext(ctx); err != nil {
		return similarityDiskIndex{}, false, err
	}
	return entry, entry.id == id, nil
}

func (b *similarityBacking) rowBytesAt(entry similarityDiskIndex, n uint32) ([similarityRowSize]byte, error) {
	var data [similarityRowSize]byte
	if n >= entry.count {
		return data, errors.New("similarity backing row out of range")
	}
	offset := entry.offset + int64(n)*similarityRowSize
	if err := similarityReadAt(b.rows, data[:], offset); err != nil {
		return data, err
	}
	if binary.LittleEndian.Uint32(data[36:40]) != similarityBackingCRC(data[:36], offset) {
		return data, errors.New("similarity backing row checksum mismatch")
	}
	return data, nil
}

func (b *similarityBacking) rowAt(entry similarityDiskIndex, n uint32) (SimilarityRecord, bool, error) {
	data, err := b.rowBytesAt(entry, n)
	if err != nil {
		return SimilarityRecord{}, false, err
	}
	rank := binary.LittleEndian.Uint64(data[24:32])
	if rank == 0 || rank > uint64(math.MaxInt) || data[32] > 1 || data[33] > 1 {
		return SimilarityRecord{}, false, errors.New("similarity backing row is invalid")
	}
	record := SimilarityRecord{Target: int64(binary.LittleEndian.Uint64(data[0:8])), Score: math.Float64frombits(binary.LittleEndian.Uint64(data[8:16])), Margin: math.Float64frombits(binary.LittleEndian.Uint64(data[16:24])), Rank: int(rank), Reciprocal: data[33] == 1}
	if record.Target <= 0 || math.IsNaN(record.Score) || math.IsInf(record.Score, 0) || math.IsNaN(record.Margin) || math.IsInf(record.Margin, 0) {
		return SimilarityRecord{}, false, fmt.Errorf("similarity backing row is invalid")
	}
	return record, data[32] == 1, nil
}

func (b *similarityBacking) markReciprocal(entry similarityDiskIndex, n uint32) error {
	data, err := b.rowBytesAt(entry, n)
	if err != nil {
		return err
	}
	offset := entry.offset + int64(n)*similarityRowSize
	data[33] = 1
	binary.LittleEndian.PutUint32(data[36:40], similarityBackingCRC(data[:36], offset))
	return similarityWriteAt(b.rows, data[:], offset)
}
