package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Send validates and appends an operation to the command FIFO. Provider
// dispatch runs afterward; the command type cannot carry credentials.
func (a *Authority) Send(ctx context.Context, cmd seam.SendCommand, sink Sink) (seam.Accepted, error) {
	accepted, _, err := a.send(ctx, cmd, sink, func(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) (*seam.Accepted, error) {
		if a.journal == nil {
			return nil, nil
		}
		if err := a.journal.BeginDispatch(ctx, cmd, accepted); err != nil {
			return nil, err
		}
		return nil, nil
	}, nil)
	return accepted, err
}
