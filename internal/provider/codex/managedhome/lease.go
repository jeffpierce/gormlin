package managedhome

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Purpose is the shared lease-purpose vocabulary carried by the managed
// broker and process launcher into a native home lease.
type Purpose string

const (
	PurposeDispatch          Purpose = "dispatch"
	PurposeModelDiscovery    Purpose = "model-discovery"
	PurposeInspect           Purpose = "inspect"
	PurposePreview           Purpose = "preview"
	PurposeStop              Purpose = "stop"
	PurposeQualification     Purpose = "qualification"
	PurposeContextCompaction Purpose = "context-compaction"
)

func (l *Lease) ObserveProcess(pid int) error {
	if l != nil && l.layout == 2 {
		return resourceFailure("creation_token_required")
	}
	if l == nil {
		return resourceFailure("lease_missing")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		if l.abandoned {
			return resourceFailure("lease_abandoned")
		}
		return resourceFailure("lease_closed")
	}
	if l.pid != 0 && l.pid != pid {
		return resourceFailure("process_id_conflict")
	}
	if pid <= 0 {
		return resourceFailure("process_id_invalid")
	}
	marker, present, err := readMarker(l.home.path, l.home.storageID())
	if err != nil || !present || marker.Nonce != l.nonce || marker.Purpose != string(l.purpose) || marker.PID != l.pid {
		return resourceFailure("lease_marker_conflict")
	}
	marker.PID = pid
	if err := atomicWrite(filepath.Join(l.home.path, markerName), markerBytes(marker), true); err != nil {
		return resourceFailure("lease_marker_update_failed")
	}
	l.pid = pid
	l.home.manager.logState("process_observed", l.home, string(l.purpose), pid)
	return nil
}

func (l *Lease) Release() error {
	if l != nil && l.layout == 2 {
		return l.releaseV2()
	}
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		if l.abandoned {
			return resourceFailure("lease_abandoned")
		}
		return nil
	}
	if l.pid > 0 {
		gone, err := processGone(l.pid)
		if err != nil || !gone {
			return resourceFailure("owned_process_not_gone")
		}
	}
	marker, present, err := readMarker(l.home.path, l.home.storageID())
	if err != nil || !present || marker.Nonce != l.nonce || marker.Purpose != string(l.purpose) || marker.PID != l.pid {
		return resourceFailure("lease_marker_conflict")
	}
	if err := os.Remove(filepath.Join(l.home.path, markerName)); err != nil {
		return resourceFailure("lease_marker_remove_failed")
	}
	if err := l.lock.Close(); err != nil {
		return resourceFailure("home_lock_close_failed")
	}
	l.closed = true
	noteLeaseClosedLocked(l)
	l.home.manager.logState("released", l.home, string(l.purpose), l.pid)
	return nil
}

func (l *Lease) Abandon() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		if l.abandoned {
			return nil
		}
		return resourceFailure("lease_closed")
	}
	if err := l.lock.Close(); err != nil {
		return resourceFailure("home_lock_close_failed")
	}
	l.closed = true
	l.abandoned = true
	noteLeaseClosedLocked(l)
	l.home.manager.logState("abandoned", l.home, string(l.purpose), l.pid)
	return nil
}

func readMarker(homePath, expectedHomeID string) (leaseMarker, bool, error) {
	data, err := boundedRead(filepath.Join(homePath, markerName), maxMarkerBytes)
	if errors.Is(err, os.ErrNotExist) {
		return leaseMarker{}, false, nil
	}
	if err != nil {
		return leaseMarker{}, false, resourceFailure("lease_marker_unavailable")
	}
	var marker leaseMarker
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&marker) != nil || decoder.Decode(&struct{}{}) != io.EOF || !markerRequiredFields(data, marker) || !validMarker(marker, expectedHomeID) {
		return leaseMarker{}, false, resourceFailure("lease_marker_conflict")
	}
	return marker, true, nil
}

func markerRequiredFields(data []byte, marker leaseMarker) bool {
	if marker.LayoutVersion != 2 {
		return true
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return false
	}
	for _, name := range []string{"owner_contract", "host", "session_id", "job_name", "pid"} {
		raw, ok := fields[name]
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return false
		}
	}
	return true
}

func manifestBytes(affinity seam.NativeHomeAffinity) []byte { return mustJSON(affinity) }
func markerBytes(marker leaseMarker) []byte                 { return mustJSON(marker) }
func mustJSON(value any) []byte                             { data, _ := json.Marshal(value); return data }

func boundedRead(path string, limit int64) ([]byte, error) {
	if err := secureEntry(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("bounded file read failed")
	}
	return data, nil
}

func contextErr(ctx context.Context) error {
	if ctx == nil {
		return resourceFailure("context_missing")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func validPurpose(purpose Purpose) bool {
	switch purpose {
	case PurposeDispatch, PurposeModelDiscovery, PurposeInspect, PurposePreview, PurposeStop, PurposeQualification, PurposeContextCompaction:
		return true
	default:
		return false
	}
}

func newNonce() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes[:]), nil
}

func resourceFailure(reason string) error {
	if reason == "" || len(reason) > 64 || strings.IndexByte(reason, 0) >= 0 {
		reason = "managed_home_failure"
	}
	return seam.TypedError{
		Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         "Managed Codex native home operation failed.",
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.managedhome", Type: reason},
	}
}
