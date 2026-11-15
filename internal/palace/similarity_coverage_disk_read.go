package palace

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type similarityCoverageReader struct {
	ctx       context.Context
	in        io.Reader
	remaining *io.LimitedReader
	budget    int64
	measure   bool
	err       error
	buf       [4096]byte
}

func (r *similarityCoverageReader) charge(n int64) {
	if r.err != nil {
		return
	}
	if n < 0 || n > r.budget {
		r.err = projectionUnavailable("Similarity coverage exceeds the available memory budget.", CauseProjectionBoundExceeded)
		return
	}
	r.budget -= n
}
func (r *similarityCoverageReader) bytes(p []byte) {
	if r.err != nil {
		return
	}
	if r.err = memoryContext(r.ctx); r.err != nil {
		return
	}
	_, r.err = io.ReadFull(r.in, p)
}
func (r *similarityCoverageReader) number() uint64 {
	var data [8]byte
	r.bytes(data[:])
	return binary.LittleEndian.Uint64(data[:])
}
func (r *similarityCoverageReader) integer() int {
	n := int64(r.number())
	if int64(int(n)) != n && r.err == nil {
		r.err = errors.New("similarity coverage integer overflow")
	}
	return int(n)
}
func (r *similarityCoverageReader) str() string {
	n := r.number()
	if r.err != nil {
		return ""
	}
	if n > uint64(r.remaining.N) || n > uint64(math.MaxInt) || n > uint64((math.MaxInt64-32)/2) {
		r.err = errors.New("invalid similarity coverage string length")
		return ""
	}
	if n > 0 {
		r.charge(int64(n)*2 + 32)
	}
	if r.err != nil {
		return ""
	}
	var b strings.Builder
	if !r.measure {
		b.Grow(int(n))
	}
	for n > 0 && r.err == nil {
		step := n
		if step > uint64(len(r.buf)) {
			step = uint64(len(r.buf))
		}
		r.bytes(r.buf[:int(step)])
		if r.err == nil && !r.measure {
			_, r.err = b.Write(r.buf[:int(step)])
		}
		n -= step
	}
	return b.String()
}
func (r *similarityCoverageReader) flag() bool {
	n := r.number()
	if n > 1 && r.err == nil {
		r.err = errors.New("invalid similarity coverage flag")
	}
	return n == 1
}
func (r *similarityCoverageReader) optionalInt() *int {
	if !r.flag() {
		return nil
	}
	n := r.integer()
	return &n
}

func similarityReadCoverage(ctx context.Context, dir string, budget int64) (*seam.PalaceScopedIndexCoverageReply, error) {
	out, _, err := similarityDecodeCoverage(ctx, dir, budget, false)
	return out, err
}

// similarityCoverageRequiredBytes validates the complete file without storing
// its cohort strings, and includes space for the converted wire cohort slice.
// The caller must hold the same immutable file lease through the later decode.
func similarityCoverageRequiredBytes(ctx context.Context, dir string) (int64, error) {
	_, used, err := similarityDecodeCoverage(ctx, dir, math.MaxInt64, true)
	return used, err
}

func similarityDecodeCoverage(ctx context.Context, dir string, budget int64, measure bool) (*seam.PalaceScopedIndexCoverageReply, int64, error) {
	if err := memoryContext(ctx); err != nil {
		return nil, 0, err
	}
	f, err := os.Open(filepath.Join(dir, "coverage"))
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if info.Size() < 4 {
		return nil, 0, io.ErrUnexpectedEOF
	}
	h := crc32.NewIEEE()
	limited := &io.LimitedReader{R: f, N: info.Size() - 4}
	r := &similarityCoverageReader{ctx: ctx, remaining: limited, in: io.TeeReader(limited, h), budget: budget}
	r.charge(int64(unsafe.Sizeof(seam.PalaceScopedIndexCoverageReply{})) + int64(unsafe.Sizeof(*r)) + 4096)
	if r.str() != similarityCoverageMagic && r.err == nil {
		r.err = errors.New("invalid similarity coverage header")
	}
	r.measure = measure
	out := &seam.PalaceScopedIndexCoverageReply{}
	out.Database = r.str()
	out.Scope = r.str()
	out.Archive = seam.PalaceArchive(r.str())
	out.Generation.Sequence = r.number()
	out.Generation.Digest = r.str()
	out.Generation.GraphRevision = r.number()
	out.Cohort.Model = r.str()
	out.Cohort.InputScheme = r.str()
	out.Cohort.ModelDigest = r.str()
	out.Cohort.Dimensions = r.integer()
	out.ConfigRevision = r.number()
	out.State = r.str()
	out.BuiltAt = r.str()
	out.CohortQualified = r.flag()
	out.Memories = r.integer()
	out.Archived = r.integer()
	out.Foundational = r.integer()
	out.Embedded = r.optionalInt()
	out.EmbeddedArchived = r.optionalInt()
	out.Missing = r.integer()
	out.LegacyUnrecorded = r.integer()
	out.NonFinite = r.integer()
	if r.flag() {
		value := math.Float64frombits(r.number())
		out.CoveragePercent = &value
	}
	present := r.flag()
	count := r.number()
	entrySize := uint64(unsafe.Sizeof(seam.PalaceIndexCoverageOtherCohort{}))
	if r.err == nil && ((!present && count != 0) || count > uint64(math.MaxInt) || count > uint64(r.remaining.N)/48 || count > uint64((math.MaxInt64-4096)/int64(entrySize*2))) {
		r.err = errors.New("invalid similarity coverage cohort count")
	}
	if r.err == nil {
		r.charge(int64(count*entrySize*2) + 4096)
	}
	wireSize := uint64(unsafe.Sizeof(seam.PalaceSimilarityOtherCohort{}))
	if r.err == nil && count > uint64((math.MaxInt64-4096)/int64(wireSize*2)) {
		r.err = errors.New("invalid similarity coverage cohort count")
	}
	if r.err == nil {
		r.charge(int64(count*wireSize*2) + 4096)
	}
	if r.err == nil && present && !measure {
		out.OtherCohorts = make([]seam.PalaceIndexCoverageOtherCohort, int(count))
	}
	for i := uint64(0); i < count && r.err == nil; i++ {
		var temporary seam.PalaceIndexCoverageOtherCohort
		c := &temporary
		if !measure {
			c = &out.OtherCohorts[int(i)]
		}
		c.Model = r.str()
		c.InputScheme = r.str()
		c.ModelDigest = r.str()
		c.Dimensions = r.integer()
		c.Memories = r.integer()
		c.Archived = r.integer()
		if r.err != nil {
			break
		}
	}
	if r.err != nil {
		return nil, 0, r.err
	}
	if limited.N != 0 {
		return nil, 0, errors.New("unexpected similarity coverage data")
	}
	var sum [4]byte
	if _, err := io.ReadFull(f, sum[:]); err != nil {
		return nil, 0, err
	}
	if binary.LittleEndian.Uint32(sum[:]) != h.Sum32() {
		return nil, 0, errors.New("similarity coverage checksum mismatch")
	}
	if err := memoryContext(ctx); err != nil {
		return nil, 0, err
	}
	return out, budget - r.budget, nil
}
