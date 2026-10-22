package main

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func assertReplay(ctx context.Context, p *profile, auth *message.Authority, producer *conversation.WorkProducer, command seam.WorkDispatchCommand) error {
	admission, err := p.store.NewWorkDispatch(producer, p.endpoint, command)
	if err != nil {
		return err
	}
	original, err := p.store.ReadWorkInvocation(ctx, producer, command.WorkOriginID)
	if err != nil {
		return err
	}
	s := &sink{}
	result, err := auth.SendWork(ctx, admission, s)
	if err != nil {
		return err
	}
	if !result.Replayed || !reflect.DeepEqual(result.Accepted, original.Accepted) {
		return errors.New("workcanary: exact replay did not return the saved acceptance")
	}
	if s.accepted != 0 || s.events != 0 || s.results != 0 || s.errors != 0 {
		return errors.New("workcanary: exact replay emitted a synthetic lifecycle")
	}
	return nil
}
