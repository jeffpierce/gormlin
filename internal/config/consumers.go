package config

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type consumerRequest struct {
	snapshot Snapshot
	done     chan error
}

// SubscribeConsumer adds a named local consumer. Callbacks run without authority
// or database locks. They must be short and may read Current, but must not
// synchronously call Read or ApplyConfig, which wait for this serial dispatcher.
func (a *Authority) SubscribeConsumer(name string, fn func(Snapshot) error) func() {
	a.mu.Lock()
	a.nextSubscriberID++
	id := a.nextSubscriberID
	a.subscribers = append(a.subscribers, subscriber{id: id, name: name, apply: fn})
	a.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			for i, sub := range a.subscribers {
				if sub.id == id {
					a.subscribers = append(a.subscribers[:i], a.subscribers[i+1:]...)
					break
				}
			}
		})
	}
}

func (a *Authority) startConsumers() {
	a.consumerQueue = make(chan consumerRequest, 16)
	a.consumerStop, a.consumerDone = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(a.consumerDone)
		var delivered uint64
		var deliveredError error
		for {
			select {
			case <-a.consumerStop:
				return
			case req := <-a.consumerQueue:
				if req.snapshot.Revision <= delivered {
					req.done <- deliveredError
					continue
				}
				err := a.deliverConsumers(req.snapshot)
				if err == nil || onlyNonBlockingConsumerErrors(err) {
					delivered = req.snapshot.Revision
					deliveredError = err
				}
				req.done <- err
			}
		}
	}()
}

// Close stops notification delivery. Call after the host refresh loop stops
// and before closing its ledger. Registered callbacks are local, bounded work.
func (a *Authority) Close() {
	if a.consumerStop == nil {
		return
	}
	a.closeOnce.Do(func() { close(a.consumerStop) })
	<-a.consumerDone
}

func (a *Authority) refreshConsumers(ctx context.Context, s Snapshot) error {
	req := consumerRequest{snapshot: cloneSnapshot(s), done: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.consumerStop:
		return errors.New("configuration authority closed")
	case a.consumerQueue <- req:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.consumerStop:
		return errors.New("configuration authority closed")
	case err := <-req.done:
		return err
	}
}

func (a *Authority) deliverConsumers(s Snapshot) error {
	a.mu.Lock()
	if s.Revision < a.revision {
		s = a.snapshotLocked()
	} else {
		a.config, a.revision = cloneConfig(s.Config), s.Revision
	}
	subs := append([]subscriber(nil), a.subscribers...)
	a.mu.Unlock()
	var failures []error
	for _, sub := range subs {
		err := invokeConsumer(sub, s)
		outcome, code := "applied", ""
		if err != nil {
			outcome, code = "failed", "consumer_failed"
			failures = append(failures, err)
		}
		if saveErr := a.recordConsumer(s.Revision, sub, outcome, code); saveErr != nil {
			failures = append(failures, saveErr)
		}
		cause := ""
		if err != nil {
			cause = err.Error()
		}
		a.log.Info("configuration consumer observed", "module", "config", "receipt", true, "revision", s.Revision, "consumer_id", sub.id, "consumer", sub.name, "outcome", outcome, "error_code", code, "cause", cause)
	}
	return errors.Join(failures...)
}

func invokeConsumer(sub subscriber, s Snapshot) (err error) {
	defer func() {
		if panicValue := recover(); panicValue != nil {
			err = fmt.Errorf("%s panicked: %v", sub.name, panicValue)
		}
	}()
	if sub.apply != nil {
		if applyErr := sub.apply(cloneSnapshot(s)); applyErr != nil {
			return fmt.Errorf("%s: %w", sub.name, applyErr)
		}
		return nil
	}
	if sub.fn != nil {
		sub.fn(cloneSnapshot(s))
	}
	return nil
}

func (a *Authority) recordConsumer(revision uint64, sub subscriber, outcome, code string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO configuration_consumers(event_id,command_id,revision,consumer_id,outcome,error_code,created_at) VALUES(?,(SELECT command_id FROM configuration_actions WHERE resulting_revision=?),?,?,?,?,?)`, seam.NewOpaqueID(), revision, revision, fmt.Sprintf("%s:%d", sub.name, sub.id), outcome, code, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	return tx.Commit()
}
