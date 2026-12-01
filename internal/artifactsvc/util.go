package artifactsvc

import (
	"context"
	"io"

	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

func validID(id string) bool { return artifact.ValidID(id) }

// ctxReader stops a long copy when its context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
