package managedhome

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	manifestName     = ".gormlin-codex-native-home.json"
	lockName         = ".gormlin-codex-native-home.lock"
	markerName       = ".gormlin-codex-native-home.lease.json"
	maxManifestBytes = 4096
	maxMarkerBytes   = 4096
)

// Manager owns only the configured root and derives every home path from a
// validated NativeHomeAffinity.
type Manager struct {
	root string
	log  *slog.Logger
}

// Home is an inert, manifest-qualified native home.
type Home struct {
	manager          *Manager
	affinity         seam.NativeHomeAffinity
	manifestAffinity seam.NativeHomeAffinity
	path             string
	directory        directoryIdentity
}

// Lease owns the exclusive OS lock and its durable marker.
type Lease struct {
	home          *Home
	lock          io.Closer
	nonce         string
	purpose       Purpose
	pid           int
	layout        uint32
	jobName       string
	creationToken string
	host          seam.HostProcessIdentity
	sessionID     uint32
	mu            sync.Mutex
	closed        bool
	abandoned     bool
	registered    bool // counted in liveLeases until it closes
}

type leaseMarker struct {
	LayoutVersion uint32                   `json:"layout_version"`
	OwnerContract string                   `json:"owner_contract,omitempty"`
	Nonce         string                   `json:"nonce"`
	Purpose       string                   `json:"purpose"`
	Host          seam.HostProcessIdentity `json:"host,omitempty"`
	SessionID     uint32                   `json:"session_id"`
	JobName       string                   `json:"job_name,omitempty"`
	PID           int                      `json:"pid"`
	CreationToken string                   `json:"creation_token,omitempty"`
}

func New(root string, log *slog.Logger) (*Manager, error) {
	root = filepath.Clean(root)
	if root == "" || !filepath.IsAbs(root) {
		return nil, resourceFailure("root_invalid")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Manager{root: root, log: log.With("module", "provider.codex.managedhome")}, nil
}

func (m *Manager) Prepare(ctx context.Context, affinity seam.NativeHomeAffinity) (*Home, error) {
	return m.prepare(ctx, affinity, true)
}

func (m *Manager) OpenExisting(ctx context.Context, affinity seam.NativeHomeAffinity) (*Home, error) {
	return m.prepare(ctx, affinity, false)
}

func (m *Manager) prepare(ctx context.Context, affinity seam.NativeHomeAffinity, create bool) (*Home, error) {
	if m == nil {
		return nil, resourceFailure("manager_missing")
	}
	if err := contextErr(ctx); err != nil {
		return nil, err
	}
	if err := affinity.Validate(); err != nil {
		return nil, resourceFailure("affinity_invalid")
	}
	if err := managedRoot(m.root, create); err != nil {
		return nil, err
	}
	preparationLock, err := m.lockPreparation(ctx, affinity)
	if err != nil {
		return nil, err
	}
	defer preparationLock.Close()
	if create && affinity.LayoutVersion == 2 {
		if err := m.adoptLegacy(ctx, affinity); err != nil {
			return nil, err
		}
	}
	homePath := filepath.Join(m.root, affinity.HomeID)
	manifestAffinity := affinity
	if !create && affinity.LayoutVersion == 1 {
		homePath, manifestAffinity, err = m.legacyExistingPath(affinity)
		if err != nil {
			return nil, err
		}
	}
	if affinity.LayoutVersion == 2 {
		var err error
		homePath, manifestAffinity, err = m.currentStoragePath(affinity)
		if err != nil {
			return nil, err
		}
	}
	home := &Home{manager: m, affinity: affinity, manifestAffinity: manifestAffinity, path: homePath}
	// Only the direct requested path can be created. A missing physical alias
	// is missing history, never permission to recreate that legacy home.
	initialize := create && homePath == filepath.Join(m.root, affinity.HomeID) && manifestAffinity == affinity
	if leaseLiveInProcess(home) {
		return m.prepareUnderLiveLease(home)
	}
	lock, err := m.lockInitializedHome(ctx, home, initialize, nil)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if marker, present, err := readMarker(homePath, home.storageID()); err != nil {
		return nil, err
	} else if present {
		if err := reconcileLease(ctx, home, marker); err != nil {
			return nil, err
		}
	}
	home.directory, err = observeHomeDirectory(home.path)
	if err != nil {
		return nil, resourceCause("home_directory_identity_unavailable", err)
	}
	if err := contextErr(ctx); err != nil {
		return nil, err
	}
	m.logState(map[bool]string{true: "prepared", false: "opened_existing"}[create], home, "", 0)
	return home, nil
}

func (m *Manager) logState(event string, h *Home, purpose string, pid int) {
	if m == nil || m.log == nil || h == nil {
		return
	}
	m.log.Info("managed native home receipt", "receipt", true, "event", event,
		"home_id", h.affinity.HomeID, "actual_home_id", h.storageID(), "purpose", purpose, "pid", pid)
}

func (h *Home) inspectManifest() (seam.NativeHomeAffinity, error) {
	path := filepath.Join(h.path, manifestName)
	data, err := boundedRead(path, maxManifestBytes)
	if errors.Is(err, os.ErrNotExist) {
		return seam.NativeHomeAffinity{}, resourceFailure("manifest_missing")
	}
	if err != nil {
		return seam.NativeHomeAffinity{}, resourceCause("manifest_unavailable", err)
	}
	return decodeManifest(data)
}

func (h *Home) checkManifest() error {
	found, err := h.inspectManifest()
	if err != nil {
		return err
	}
	if !h.manifestCompatible(found) {
		return resourceFailure("manifest_conflict")
	}
	expected := h.manifestAffinity
	if expected.IsZero() {
		expected = h.affinity
	}
	if found == expected {
		return nil
	}
	// Finish a rename whose manifest replacement was interrupted. The account
	// remains exact; stored v1 receipts are unaffected by this current manifest.
	if err := atomicWrite(filepath.Join(h.path, manifestName), manifestBytes(expected), true); err != nil {
		return resourceRetry("adoption_manifest_unavailable", err)
	}
	return nil
}

func (h *Home) manifestCompatible(found seam.NativeHomeAffinity) bool {
	expected := h.manifestAffinity
	if expected.IsZero() {
		expected = h.affinity
	}
	return found == expected || expected.LayoutVersion == 2 && found.LayoutVersion == 1 && found.AccountID == expected.AccountID && found.Namespace == expected.Namespace
}

func (h *Home) Affinity() seam.NativeHomeAffinity {
	if h == nil {
		return seam.NativeHomeAffinity{}
	}
	return h.affinity
}

func (h *Home) Path() string {
	if h == nil {
		return ""
	}
	return h.path
}

func (h *Home) Acquire(ctx context.Context, purpose Purpose) (*Lease, error) {
	if h == nil || h.manager == nil {
		return nil, resourceFailure("home_missing")
	}
	if err := contextErr(ctx); err != nil {
		return nil, err
	}
	if err := managedRoot(h.manager.root, false); err != nil {
		return nil, err
	}
	preparationLock, err := h.manager.lockPreparation(ctx, h.affinity)
	if err != nil {
		return nil, err
	}
	defer preparationLock.Close()
	if !validPurpose(purpose) {
		return nil, resourceFailure("lease_purpose_invalid")
	}
	if err := h.checkStorageMapping(); err != nil {
		return nil, err
	}
	lock, err := h.manager.lockInitializedHome(ctx, h, false, nil)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = lock.Close()
		}
	}()
	if err := h.checkStorageMapping(); err != nil {
		return nil, err
	}
	if marker, present, err := readMarker(h.path, h.storageID()); err != nil {
		return nil, err
	} else if present {
		if err := reconcileLease(ctx, h, marker); err != nil {
			return nil, err
		}
	}
	nonce, err := newNonce()
	if err != nil {
		return nil, resourceFailure("lease_nonce_failed")
	}
	marker := leaseMarker{LayoutVersion: 1, Nonce: nonce, Purpose: string(purpose)}
	if err := atomicWrite(filepath.Join(h.path, markerName), markerBytes(marker), false); err != nil {
		return nil, resourceFailure("lease_marker_write_failed")
	}
	keep = true
	h.manager.logState("acquired", h, string(purpose), 0)
	return &Lease{home: h, lock: lock, nonce: nonce, purpose: purpose, layout: 1}, nil
}
