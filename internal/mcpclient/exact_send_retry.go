package mcpclient

import (
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Retain hashes only, in this process, for recently uncertain sends. This is
// warning evidence, never permission, and never authorizes a second dispatch.
const reviewedRetryLimit = 256
const reviewedRetryAge = 24 * time.Hour

type reviewedRetryKey [sha256.Size]byte

type reviewedRetryReceipt struct {
	at     time.Time
	serial uint64
}

func reviewedSendRetryKey(execution tools.ExecutionContext, route string, e toolperm.ExactEffect, args json.RawMessage) reviewedRetryKey {
	target := execution.ConversationTarget.ConversationID
	origin := execution.AcceptedOrigin
	if target == "" || origin == nil {
		return reviewedRetryKey{}
	}
	principal := origin.Endpoint.PrincipalID
	if principal == "" && origin.Work != nil {
		principal = origin.Work.Producer.PrincipalID
	}
	if principal == "" {
		return reviewedRetryKey{}
	}
	// CanonicalReviewedArguments has already rejected ambiguous fields.
	// The connector's prepared wire arguments bind the actual account.
	key, err := json.Marshal([]string{string(principal), string(target), route, e.Account, e.Tool, e.SchemaVersion, string(args)})
	if err != nil {
		return reviewedRetryKey{}
	}
	return sha256.Sum256(key)
}

func (m *Manager) previousUncertainSend(key reviewedRetryKey) uint64 {
	if key == (reviewedRetryKey{}) {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	receipt := m.uncertainSends[key]
	if time.Since(receipt.at) > reviewedRetryAge {
		delete(m.uncertainSends, key)
		return 0
	}
	return receipt.serial
}

func (m *Manager) rememberReviewedSend(send *reviewedSend, end callEnd, err error) {
	if send.retryKey == (reviewedRetryKey{}) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil && !end.remoteIsError {
		// Do not clear a newer uncertainty from another overlapping call.
		if m.uncertainSends[send.retryKey].serial == send.priorRetry {
			delete(m.uncertainSends, send.retryKey)
		}
		return
	}
	if end.effect == seam.EffectNone {
		return
	}
	if m.uncertainSends == nil {
		m.uncertainSends = make(map[reviewedRetryKey]reviewedRetryReceipt)
	}
	if _, found := m.uncertainSends[send.retryKey]; !found && len(m.uncertainSends) >= reviewedRetryLimit {
		var oldest reviewedRetryKey
		var serial uint64
		for key, row := range m.uncertainSends {
			if serial == 0 || row.serial < serial {
				oldest, serial = key, row.serial
			}
		}
		delete(m.uncertainSends, oldest)
	}
	m.uncertainSendSequence++
	m.uncertainSends[send.retryKey] = reviewedRetryReceipt{at: time.Now(), serial: m.uncertainSendSequence}
}
