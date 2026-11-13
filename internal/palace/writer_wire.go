// Gormlin-native; nothing ported.
//
// writer_wire.go renders stored stamps onto the wire as seam.WrittenBy.
// The label is the short human string. Composition may install a resolver
// that turns an in-app principal into "<display name>, in Gormlin"; without
// one the label for an in-app writer is its principal, which is the exact
// standing agent id and never a guess.
package palace

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WriterLabeler turns a stored stamp into its short label. It must be pure and
// cheap: it runs while the Store holds a read of a snapshot.
type WriterLabeler func(seam.WriterStamp) string

// SetWriterLabeler installs the composition's label resolver. nil restores the
// default labels.
func (s *Store) SetWriterLabeler(labeler WriterLabeler) {
	if s == nil {
		return
	}
	if labeler == nil {
		s.labeler.Store(nil)
		return
	}
	s.labeler.Store(&labeler)
}

func (s *Store) writerLabel(stamp seam.WriterStamp) string {
	if s != nil {
		if labeler := s.labeler.Load(); labeler != nil && *labeler != nil {
			if label := strings.TrimSpace((*labeler)(stamp)); label != "" {
				return label
			}
		}
	}
	return defaultWriterLabel(stamp)
}

func defaultWriterLabel(stamp seam.WriterStamp) string {
	switch stamp.Kind {
	case seam.WriterKindToolFace:
		if id := strings.TrimPrefix(stamp.Principal, "face:"); id != "" {
			return "face " + id
		}
		return "face"
	case seam.WriterKindMemoryBankGUI:
		return "Memory Bank"
	case seam.WriterKindBrowserImport:
		return "browser import"
	case seam.WriterKindMaintenanceRepair:
		return "maintenance repair"
	case seam.WriterKindHostAPI:
		return "host API"
	case WriterKindIndexWorker:
		return "index worker"
	case WriterKindAutoEmbedWorker:
		return "automatic embedding"
	}
	if stamp.Principal != "" {
		return stamp.Principal
	}
	return stamp.Kind
}

// writtenBy renders a stored stamp. A nil stamp is a legacy record and reads
// "writer not recorded". It never returns nil.
func (s *Store) writtenBy(stamp *seam.WriterStamp) *seam.WrittenBy {
	var label string
	if stamp != nil {
		label = s.writerLabel(*stamp)
	}
	out := seam.NewWrittenBy(stamp, label)
	return &out
}

// writtenByFor renders a stamp for a service that holds a ProjectionSource
// rather than a Store (recall, bootstrap). When the source is the Store, its
// installed labeler applies; otherwise the default labels do.
func writtenByFor(source any, stamp *seam.WriterStamp) *seam.WrittenBy {
	store, _ := source.(*Store)
	return store.writtenBy(stamp)
}

// memoryWriter is the stamp a memory output shape reports: the last writer.
// A legacy row edited after tracking began has UpdatedBy and no CreatedBy; a
// row never edited has both equal. nil stays nil.
func memoryWriter(memory Memory) *seam.WriterStamp {
	if memory.UpdatedBy != nil {
		return memory.UpdatedBy
	}
	return memory.CreatedBy
}
