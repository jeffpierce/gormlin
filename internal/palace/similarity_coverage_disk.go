package palace

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const similarityCoverageMagic = "GMSCOV01"

// The file is disposable and never read on restart. Its checksum detects
// accidental same-length corruption, not hostile modification.
type similarityCoverageWriter struct {
	ctx context.Context
	out *bufio.Writer
	err error
}

func (w *similarityCoverageWriter) bytes(p []byte) {
	if w.err != nil {
		return
	}
	if w.err = memoryContext(w.ctx); w.err != nil {
		return
	}
	_, w.err = w.out.Write(p)
}
func (w *similarityCoverageWriter) number(n uint64) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], n)
	w.bytes(buf[:])
}
func (w *similarityCoverageWriter) str(s string) {
	w.number(uint64(len(s)))
	for len(s) > 0 && w.err == nil {
		if w.err = memoryContext(w.ctx); w.err != nil {
			return
		}
		n := len(s)
		if n > 4096 {
			n = 4096
		}
		_, w.err = w.out.WriteString(s[:n])
		s = s[n:]
	}
}
func (w *similarityCoverageWriter) optionalInt(v *int) {
	if v == nil {
		w.number(0)
		return
	}
	w.number(1)
	w.number(uint64(int64(*v)))
}

func similarityWriteCoverage(ctx context.Context, dir string, r *seam.PalaceScopedIndexCoverageReply) (err error) {
	if r == nil {
		return errors.New("similarity coverage is missing")
	}
	return similarityWriteCoverageParts(ctx, dir, r, r.OtherCohorts != nil, len(r.OtherCohorts), func(w *similarityCoverageWriter) {
		for _, c := range r.OtherCohorts {
			w.cohort(c.Model, c.InputScheme, c.ModelDigest, c.Dimensions, c.Memories, c.Archived)
			if w.err != nil {
				return
			}
		}
	})
}

func (w *similarityCoverageWriter) cohort(model, scheme, digest string, dimensions, memories, archived int) {
	w.str(model)
	w.str(scheme)
	w.str(digest)
	w.number(uint64(int64(dimensions)))
	w.number(uint64(int64(memories)))
	w.number(uint64(int64(archived)))
}

// Called only inside the coverage owner's scoped-state callback; no state or
// slice is retained after the serializer returns.
func similarityWriteCoverageState(ctx context.Context, dir string, st *indexCoverageState) error {
	if st == nil || !cohortComplete(st.builtUnder.Cohort) {
		return errors.New("similarity coverage state is unqualified")
	}
	c := st.builtUnder.Cohort
	r := seam.PalaceScopedIndexCoverageReply{
		Database: st.generation.Database, Scope: "eligible", Archive: seam.PalaceArchiveAll,
		Generation:     seam.PalaceIndexCoverageGeneration{Sequence: st.generation.Sequence, Digest: st.generation.Digest, GraphRevision: st.generation.GraphRevision},
		Cohort:         seam.PalaceIndexCoverageCohort{Model: c.Model, InputScheme: c.InputScheme, ModelDigest: c.ModelDigest, Dimensions: c.Dimensions},
		ConfigRevision: st.builtUnder.ConfigRevision, State: string(st.state), CohortQualified: true,
		Memories: st.counts.Memories, Archived: st.counts.Archived, Foundational: st.counts.Foundational,
		Embedded: &st.counts.Embedded, EmbeddedArchived: &st.counts.EmbeddedArchived,
		Missing: st.counts.Missing, LegacyUnrecorded: st.counts.LegacyUnrecorded, NonFinite: st.counts.NonFinite,
	}
	if !st.builtAt.IsZero() {
		r.BuiltAt = st.builtAt.Format(time.RFC3339Nano)
	}
	if st.counts.Memories > 0 {
		percent := float64(st.counts.Embedded) / float64(st.counts.Memories) * 100
		r.CoveragePercent = &percent
	}
	return similarityWriteCoverageParts(ctx, dir, &r, true, len(st.counts.OtherCohorts), func(w *similarityCoverageWriter) {
		for _, other := range st.counts.OtherCohorts {
			w.cohort(other.Cohort.Model, other.Cohort.InputScheme, other.Cohort.ModelDigest,
				other.Cohort.Dimensions, other.Memories, other.Archived)
			if w.err != nil {
				return
			}
		}
	})
}

func similarityWriteCoverageParts(ctx context.Context, dir string, r *seam.PalaceScopedIndexCoverageReply, present bool, count int, cohorts func(*similarityCoverageWriter)) (err error) {
	if err = memoryContext(ctx); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "coverage"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	h := crc32.NewIEEE()
	w := &similarityCoverageWriter{ctx: ctx, out: bufio.NewWriterSize(io.MultiWriter(f, h), 4096)}
	w.str(similarityCoverageMagic)
	w.str(r.Database)
	w.str(r.Scope)
	w.str(string(r.Archive))
	w.number(r.Generation.Sequence)
	w.str(r.Generation.Digest)
	w.number(r.Generation.GraphRevision)
	w.str(r.Cohort.Model)
	w.str(r.Cohort.InputScheme)
	w.str(r.Cohort.ModelDigest)
	w.number(uint64(int64(r.Cohort.Dimensions)))
	w.number(r.ConfigRevision)
	w.str(r.State)
	w.str(r.BuiltAt)
	if r.CohortQualified {
		w.number(1)
	} else {
		w.number(0)
	}
	w.number(uint64(int64(r.Memories)))
	w.number(uint64(int64(r.Archived)))
	w.number(uint64(int64(r.Foundational)))
	w.optionalInt(r.Embedded)
	w.optionalInt(r.EmbeddedArchived)
	w.number(uint64(int64(r.Missing)))
	w.number(uint64(int64(r.LegacyUnrecorded)))
	w.number(uint64(int64(r.NonFinite)))
	if r.CoveragePercent == nil {
		w.number(0)
	} else {
		w.number(1)
		w.number(math.Float64bits(*r.CoveragePercent))
	}
	if present {
		w.number(1)
	} else {
		w.number(0)
	}
	w.number(uint64(count))
	cohorts(w)
	if w.err != nil {
		return w.err
	}
	if err = w.out.Flush(); err != nil {
		return err
	}
	if err = memoryContext(ctx); err != nil {
		return err
	}
	var sum [4]byte
	binary.LittleEndian.PutUint32(sum[:], h.Sum32())
	n, err := f.Write(sum[:])
	if err != nil {
		return err
	}
	if n != len(sum) {
		return io.ErrShortWrite
	}
	return memoryContext(ctx)
}

// similarityCoverageRetainedBytes is a conservative allocation estimate for
// a retained receipt, excluding the separately converted wire cohort slice.
func similarityCoverageRetainedBytes(r *seam.PalaceScopedIndexCoverageReply) (int64, error) {
	if r == nil {
		return 0, nil
	}
	total := int64(unsafe.Sizeof(*r)) + 4096
	add := func(n int64) error {
		if n < 0 || n > math.MaxInt64-total {
			return errors.New("similarity coverage size overflow")
		}
		total += n
		return nil
	}
	addString := func(s string) error {
		if len(s) == 0 {
			return nil
		}
		if int64(len(s)) > (math.MaxInt64-32)/2 {
			return errors.New("similarity coverage size overflow")
		}
		return add(int64(len(s))*2 + 32)
	}
	for _, value := range []string{r.Database, r.Scope, string(r.Archive), r.Generation.Digest,
		r.Cohort.Model, r.Cohort.InputScheme, r.Cohort.ModelDigest, r.State, r.BuiltAt} {
		if err := addString(value); err != nil {
			return 0, err
		}
	}
	size := int64(unsafe.Sizeof(seam.PalaceIndexCoverageOtherCohort{}))
	if int64(cap(r.OtherCohorts)) > (math.MaxInt64-4096)/(size*2) {
		return 0, errors.New("similarity coverage size overflow")
	}
	if err := add(int64(cap(r.OtherCohorts))*size*2 + 4096); err != nil {
		return 0, err
	}
	for _, c := range r.OtherCohorts {
		for _, value := range []string{c.Model, c.InputScheme, c.ModelDigest} {
			if err := addString(value); err != nil {
				return 0, err
			}
		}
	}
	return total, nil
}
