package palace

import (
	"errors"
	"log/slog"
)

// A file remains open until its generation is retired and all active readers
// have released their leases. The projection mutex protects these fields.
type similarityFileState struct {
	backing       *similarityBacking
	session       *similarityTempSession
	readers       int
	retired       bool
	hasCoverage   bool
	retainedBytes int64
}

// Compact after deletion so retained map capacity follows the live, accounted
// generation states rather than every database observed in the past.
func (p *SimilarityProjection) compactSimilarityBuiltLocked() {
	if len(p.built) == 0 {
		p.built = nil
		return
	}
	compact := make(map[string]*similarityBuilt, len(p.built))
	for database, built := range p.built {
		compact[database] = built
	}
	p.built = compact
}

func (p *SimilarityProjection) retireSimilarityLocked(b *similarityBuilt) *similarityFileState {
	if b == nil || b.file == nil {
		return nil
	}
	f := b.file
	f.retired = true
	if f.readers == 0 {
		return f
	}
	return nil
}

func (p *SimilarityProjection) closeSimilarityFile(f *similarityFileState) error {
	if f == nil {
		return nil
	}
	err := errors.Join(f.backing.close(), f.session.Close())
	if f.retainedBytes > 0 {
		similarityMemory.Release(f.retainedBytes)
		f.retainedBytes = 0
	}
	if err != nil {
		log := p.log
		if log == nil {
			log = slog.Default()
		}
		log.Warn("similarity temporary data cleanup failed", "module", "palace.similarity", "cause", err)
	}
	return err
}

func (p *SimilarityProjection) leaseSimilarity(database string, id uint64) (*similarityFileState, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.built[database]
	if b == nil || b.identity != id {
		return nil, false
	}
	if b.file != nil {
		b.file.readers++
	}
	return b.file, true
}

func (p *SimilarityProjection) releaseSimilarity(f *similarityFileState) {
	if f == nil {
		return
	}
	p.mu.Lock()
	f.readers--
	closeNow := f.retired && f.readers == 0
	p.mu.Unlock()
	if closeNow {
		_ = p.closeSimilarityFile(f)
	}
}

// Close fences and cancels builders (background builds stop between blocks and
// are waited for), saves every maintained state whose saved copy is behind
// (similarity_persist.go), retires complete states, and does not wait for
// existing readers; their final release closes and removes the backing.
func (p *SimilarityProjection) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	for _, job := range p.jobs {
		job.cancel()
	}
	dirty := map[string]*similarityBuilt{}
	for name, b := range p.built {
		if b.corpus != nil && b.savedDigest != b.generation.Digest {
			dirty[name] = b
		}
	}
	var cleanup []*similarityFileState
	for name, b := range p.built {
		if f := p.retireSimilarityLocked(b); f != nil {
			cleanup = append(cleanup, f)
		}
		delete(p.built, name)
	}
	p.built = nil
	for _, gate := range p.gates {
		gate.discarded = true
		if gate.cancel != nil {
			gate.cancel()
		}
	}
	p.mu.Unlock()
	p.stopWrites()
	p.jobsRunning.Wait()
	for name, b := range dirty {
		p.saveBuiltAt(name, b, false)
	}
	if p.store != nil {
		p.store.unregisterSimilarityProjection(p)
	}
	var err error
	for _, f := range cleanup {
		err = errors.Join(err, p.closeSimilarityFile(f))
	}
	return err
}

// SetCoverageProjection installs the canonical owner before requests begin.
func (p *SimilarityProjection) SetCoverageProjection(coverage *IndexCoverage) {
	p.mu.Lock()
	p.coverage = coverage
	p.mu.Unlock()
}
