package onboardinglocal

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

// createSetupStage records the proposed path before an exclusive create. A
// crash after creation and before the identity write stays unconfirmed.
func (m *Manager) createSetupStage(op *operation, root, prefix, suffix, kind string) (string, string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", "", err
	}
	path := filepath.Join(root, prefix+hex.EncodeToString(random[:])+suffix)
	pathOwner, stageOwner := m.tryNewSetupStageOwner(op, path)
	if pathOwner == nil {
		return "", "", errors.New("setup staging path is already owned")
	}
	entered := false
	defer func() { m.finishNewSetupStage(path, pathOwner, stageOwner, entered) }()
	id, err := m.reserveSetupResource(op, kind, root, path, "")
	if err != nil {
		return "", "", err
	}
	if op == nil || id == "" {
		return "", "", errors.New("setup staging resource owner is unavailable")
	}
	m.bindSetupStageResource(stageOwner, id)
	var handle setupStageHandle
	var identity string
	var created bool
	entered = true
	if op.kind == "embedding_setup" {
		handle, identity, created, err = createOwnedSetupStage(path)
	} else {
		err = os.Mkdir(path, 0700)
		if err == nil {
			created = true
			identity, err = setupStageIdentity(path)
		}
	}
	if handle != nil {
		m.mu.Lock()
		if m.setupStageHandles == nil {
			m.setupStageHandles = make(map[string]setupStageHandle)
		}
		m.setupStageHandles[path] = handle
		m.bumpSetupProjection()
		m.mu.Unlock()
	}
	if err != nil {
		state := "unconfirmed"
		if !created && (errors.Is(err, os.ErrExist) || errors.Is(err, errSetupStageParentUnsupported)) {
			state = "not_created"
		}
		if created {
			m.mu.Lock()
			if m.retainedPaths == nil {
				m.retainedPaths = make(map[string]*operation)
			}
			m.retainedPaths[path] = op
			m.bumpSetupProjection()
			m.mu.Unlock()
		}
		return "", "", errors.Join(err, m.settleSetupResource(op, id, state))
	}
	err = m.observeSetupResource(op, id, setupResourceIdentity{Filesystem: identity})
	if err != nil {
		// The directory exists, but its identity or its durable observation is
		// unknown. Keep it owned; neither cleanup nor another effect may guess.
		m.mu.Lock()
		if m.retainedPaths == nil {
			m.retainedPaths = make(map[string]*operation)
		}
		m.retainedPaths[path] = op
		m.bumpSetupProjection()
		m.mu.Unlock()
		return "", "", errors.Join(err, m.settleSetupResource(op, id, "unconfirmed"))
	}
	return path, id, nil
}

// A saved path alone is never sufficient cleanup authority. This comparison
// is for the live owner only; it does not authorize cleanup after restart.
func (m *Manager) verifySetupStageForCleanup(op *operation, path string) error {
	completed, err := m.qualifyOwnedSetupStageRetry(op, path)
	if err != nil || completed {
		return err
	}
	id, expected, err := m.setupResourcePathIdentity(op, path)
	if err != nil || id == "" {
		return err
	}
	actual, err := setupStageIdentity(path)
	if err != nil || actual != expected {
		return errors.New("setup staging directory identity changed or is unavailable")
	}
	return nil
}
