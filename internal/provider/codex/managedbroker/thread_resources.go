package managedbroker

import (
	"errors"
	"io"
)

type threadResourceKey struct {
	threadID string
	key      string
}

const HostMCPServerName = "gormlin_host"

type threadResource struct {
	closer       io.Closer
	previousTurn string
}

// ThreadResource returns a resource retained for this exact native thread and
// broker generation. The caller must not close a resource it only borrowed.
func (p *Participant) ThreadResource(threadID, key string) (io.Closer, bool, error) {
	if err := p.validateThreadResourceAccess(threadID, key); err != nil {
		return nil, false, err
	}
	b := p.broker
	b.owner.mu.Lock()
	defer b.owner.mu.Unlock()
	if err := p.validateThreadResourceLocked(threadID); err != nil {
		return nil, false, err
	}
	resource, ok := b.threadResources[threadResourceKey{threadID: threadID, key: key}]
	return resource.closer, ok, nil
}

// RetainThreadResource transfers ownership to this broker process generation.
// Participant.Close does not release it; broker shutdown does.
func (p *Participant) RetainThreadResource(threadID, key string, resource io.Closer) error {
	if err := p.validateThreadResourceAccess(threadID, key); err != nil {
		return err
	}
	if resource == nil {
		return failure("thread_resource_missing")
	}
	b := p.broker
	b.owner.mu.Lock()
	defer b.owner.mu.Unlock()
	if err := p.validateThreadResourceLocked(threadID); err != nil {
		return err
	}
	if b.threadResources == nil {
		b.threadResources = make(map[threadResourceKey]threadResource)
	}
	resourceKey := threadResourceKey{threadID: threadID, key: key}
	if _, exists := b.threadResources[resourceKey]; exists {
		return failure("thread_resource_already_retained")
	}
	b.threadResources[resourceKey] = threadResource{closer: resource}
	return nil
}

func (p *Participant) validateThreadResourceAccess(threadID, key string) error {
	if p == nil || p.broker == nil || !identifier(threadID) || !identifier(key) {
		return failure("thread_resource_identity_invalid")
	}
	return nil
}

func (p *Participant) validateThreadResourceLocked(threadID string) error {
	b := p.broker
	if p.thread != threadID || p.closing || p.released || p.failure != nil ||
		b.closing || b.err != nil || b.process == nil || !b.participants[p] {
		return failure("thread_resource_owner_unavailable")
	}
	return nil
}

func (b *broker) detachThreadResourcesLocked() []io.Closer {
	if len(b.threadResources) == 0 {
		b.threadResources = nil
		return nil
	}
	resources := make([]io.Closer, 0, len(b.threadResources))
	for _, resource := range b.threadResources {
		resources = append(resources, resource.closer)
	}
	b.threadResources = nil
	return resources
}

func closeThreadResources(resources []io.Closer) error {
	var closeErr error
	for _, resource := range resources {
		if resource != nil {
			closeErr = errors.Join(closeErr, resource.Close())
		}
	}
	return closeErr
}
