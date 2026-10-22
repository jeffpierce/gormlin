package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// WorkProducerValidator proves the producer's real durable resource while the
// admission transaction owns the ledger writer. It must not perform I/O other
// than reads through tx.
type WorkProducerValidator func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error

// WorkProducer is an opaque, host-owned capability. Its fields intentionally
// remain private: page input can name an action, but cannot manufacture the
// resource authority that admits it.
type WorkProducer struct {
	store     *Store
	lifetime  context.Context
	identity  seam.WorkProducerIdentity
	validator WorkProducerValidator
}

// NewWorkProducer creates a capability bound to one Store, lifetime, identity,
// and resource authority. The callback is required because an identity alone
// is not proof that the host still owns its resource.
func (s *Store) NewWorkProducer(lifetime context.Context, identity seam.WorkProducerIdentity, validator WorkProducerValidator) (*WorkProducer, error) {
	if s == nil || s.ledger == nil || lifetime == nil || lifetime.Err() != nil || !validProducerIdentity(identity) || validator == nil {
		return nil, producerUnavailable("producer_capability_invalid")
	}
	return &WorkProducer{store: s, lifetime: lifetime, identity: identity, validator: validator}, nil
}

// SetWorkBindingValidator installs the configuration authority used by child
// admission. Store composition calls this before sharing the Store. A second
// installation is ignored so a running Store cannot silently change owners.
func (s *Store) SetWorkBindingValidator(check func(context.Context, *ledger.WriteTx, uint64, seam.WorkBindingIntent) error) {
	if s == nil || check == nil || s.workBindingValidator != nil {
		return
	}
	s.workBindingValidator = check
}

// SetWorkDispatchValidator installs the same-writer runtime/binding fence for
// provider admission. It is deliberately write-once before host sharing.
func (s *Store) SetWorkDispatchValidator(check func(context.Context, *ledger.WriteTx, uint64, seam.WorkBindingIntent, seam.Accepted) error) {
	if s == nil || check == nil || s.workDispatchValidator != nil {
		return
	}
	s.workDispatchValidator = check
}

// These writer-owned checks qualify v2 work without manufacturing a binding.
func (s *Store) SetWorkRouteModelValidators(
	check func(context.Context, *ledger.WriteTx, uint64, seam.RouteModelCoordinate) error,
	dispatch func(context.Context, *ledger.WriteTx, uint64, seam.RouteModelCoordinate, seam.Accepted) error,
) {
	if s == nil || check == nil || dispatch == nil || s.workRouteModelValidator != nil || s.workRouteModelDispatchValidator != nil {
		return
	}
	s.workRouteModelValidator, s.workRouteModelDispatchValidator = check, dispatch
}

func validProducerIdentity(identity seam.WorkProducerIdentity) bool {
	return boundedIdentity(identity.Kind, 64) && boundedIdentity(string(identity.ResourceID), 512) &&
		boundedIdentity(string(identity.PrincipalID), 512) && boundedIdentity(string(identity.StandingAgentID), 512) &&
		boundedIdentity(string(identity.ConversationID), 512)
}

func boundedIdentity(value string, limit int) bool {
	return value != "" && utf8.ValidString(value) && len(value) <= limit
}

func (p *WorkProducer) validFor(s *Store) error {
	if p == nil || s == nil || p.store != s || !validProducerIdentity(p.identity) || p.validator == nil || p.lifetime == nil {
		return producerUnavailable("producer_capability_invalid")
	}
	if err := p.lifetime.Err(); err != nil {
		return producerUnavailable("producer_capability_ended")
	}
	return nil
}

func producerUnavailable(reason string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "The work producer is unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func producerKey(identity seam.WorkProducerIdentity) (string, error) {
	body, err := json.Marshal(identity)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func typedAdmissionError(err error, code seam.Code, phase seam.Phase, reason, message string) error {
	if err == nil {
		return nil
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed
	}
	return seam.TypedError{Code: code, Phase: phase, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}
