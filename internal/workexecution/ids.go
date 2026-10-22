package workexecution

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func captureID(origin seam.OpaqueID, revision int64, source seam.ChildResultSource) seam.OpaqueID {
	return semanticID("child-result-capture", struct {
		Origin   seam.OpaqueID          `json:"origin"`
		Revision int64                  `json:"revision"`
		Source   seam.ChildResultSource `json:"source"`
	}{origin, revision, source})
}

func publicationID(result seam.OpaqueID, parent seam.ConversationCoordinate, binding seam.WorkBindingIntent, producerRevision int64, revision uint64) seam.OpaqueID {
	return semanticID("child-result-publication", struct {
		Result           seam.OpaqueID               `json:"result"`
		Parent           seam.ConversationCoordinate `json:"parent"`
		Binding          seam.WorkBindingIntent      `json:"binding"`
		ProducerRevision int64                       `json:"producer_revision"`
		Revision         uint64                      `json:"revision"`
	}{result, parent, binding, producerRevision, revision})
}

func semanticID(action string, command any) seam.OpaqueID {
	body, err := json.Marshal(struct {
		Action  string `json:"action"`
		Command any    `json:"command"`
	}{action, command})
	if err != nil {
		return seam.OpaqueID(action + "-invalid")
	}
	sum := sha256.Sum256(body)
	return seam.OpaqueID(action + "-" + hex.EncodeToString(sum[:]))
}

func (e *Executor) delayed(origin seam.OpaqueID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	state, ok := e.backoff[string(origin)]
	return ok && time.Now().Before(state.until)
}

func (e *Executor) hold(origin seam.OpaqueID, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := string(origin)
	if _, exists := e.backoff[key]; !exists && len(e.backoff) >= maxCacheEntries {
		e.backoff = make(map[string]retryState)
	}
	state := e.backoff[key]
	if state.delay <= 0 {
		state.delay = 2 * time.Second
	} else {
		state.delay *= 2
		if state.delay > maxBackoff {
			state.delay = maxBackoff
		}
	}
	state.until = time.Now().Add(state.delay)
	e.backoff[key] = state
	_ = err
}

func (e *Executor) clearHold(origin seam.OpaqueID) {
	e.mu.Lock()
	delete(e.backoff, string(origin))
	e.mu.Unlock()
}

func safeID(id seam.OpaqueID) string {
	value := string(id)
	if len(value) > 128 {
		return value[:128]
	}
	return value
}

func boundedError(err error) string {
	if err == nil {
		return ""
	}
	stage := errorStage(err)
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause := typed.UnderlyingCause.Type
		if cause == "" {
			cause = typed.UnderlyingCause.Source
		}
		return trim(fmt.Sprintf("stage=%s code=%s cause=%s", stage, typed.Code, cause), 256)
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		return trim(fmt.Sprintf("stage=%s type=%T code=%d", stage, coded, coded.Code()), 256)
	}
	return trim(fmt.Sprintf("stage=%s type=%T", stage, innermostError(err)), 256)
}

func innermostError(err error) error {
	for {
		unwrapped := errors.Unwrap(err)
		if unwrapped == nil {
			return err
		}
		err = unwrapped
	}
}

func isMissing(err error) bool {
	if err == nil {
		return false
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.Code == seam.CodeConversationMissing
	}
	return false
}

func isExecutionEnrollmentMissing(err error) bool {
	if err == nil {
		return false
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.Code == seam.CodeConversationMissing && typed.UnderlyingCause.Type == "execution_enrollment_missing"
	}
	return false
}

func protocol(cause string) error {
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation:    seam.PresentationPolicyHold,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/workexecution", Type: cause}}
}

func boundedTyped(err *seam.TypedError) string {
	if err == nil {
		return "unknown"
	}
	return trim(fmt.Sprintf("%s:%s", err.Code, err.UnderlyingCause.Type), 256)
}

func trim(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
