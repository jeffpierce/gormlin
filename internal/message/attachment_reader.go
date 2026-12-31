package message

import (
	"context"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/objects"
)

// attachmentReader returns the reader a document attachment is read through.
// An operator file may be up to objects.MaxAttachmentSize (128 MiB, the
// composer's file bound), which the global object store refuses on both Put
// and Read, so the store is copied with Limit raised to that bound. The
// caller's own reader is never widened in place, and a store that already
// allows more keeps its own Limit.
//
// It is scoped to document work: reading an image through it would admit an
// image object larger than the global bound, so image hydration keeps the
// ordinary reader. A reader that is not an objects.Store passes through
// unchanged.
func attachmentReader(r ImageObjectReader) ImageObjectReader {
	switch store := r.(type) {
	case *objects.Store:
		if store == nil {
			return r
		}
		scoped := *store
		scoped.Limit = attachmentObjectLimit(scoped.Limit)
		return &scoped
	case objects.Store:
		scoped := store
		scoped.Limit = attachmentObjectLimit(scoped.Limit)
		return scoped
	default:
		return r
	}
}

// attachmentObjectLimit raises a store's own Limit to the attachment bound,
// never lowering one that already permits more.
func attachmentObjectLimit(limit int64) int64 {
	if limit > objects.MaxAttachmentSize {
		return limit
	}
	return objects.MaxAttachmentSize
}

// openStableAttachment shares the store's digest verification across ZIP
// previews and pages. Check the open file and path again before serving bytes.
func openStableAttachment(ctx context.Context, r ImageObjectReader, ref objects.Ref) (*os.File, func() error, error) {
	store, ok := r.(interface {
		OpenStable(context.Context, objects.Ref) (*os.File, func() error, error)
	})
	if !ok {
		return nil, nil, fmt.Errorf("bounded attachment file unavailable from object reader")
	}
	return store.OpenStable(ctx, ref)
}
