package credentialauthority

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Options struct {
	Ledger          *ledger.Ledger
	Logger          *slog.Logger
	Adapters        []SourceAdapter
	Clock           func() time.Time
	FingerprintKey  FingerprintKeyProvider
	ConfigValidator ConfigValidator
	Qualifications  map[string]CredentialQualification
}

type Authority struct {
	ledger          *ledger.Ledger
	log             *slog.Logger
	clock           func() time.Time
	fingerprintKey  FingerprintKeyProvider
	configValidator ConfigValidator
	adapters        map[string]SourceAdapter
	qualifications  map[string]CredentialQualification
	mu              sync.RWMutex
	closed          bool
}

func New(options Options) (*Authority, error) {
	if options.Ledger == nil || options.ConfigValidator == nil {
		return nil, validationFailure("authority_dependencies_missing")
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	clock := options.Clock
	if clock == nil {
		clock = time.Now
	}
	adapters := make(map[string]SourceAdapter, len(options.Adapters))
	for _, adapter := range options.Adapters {
		if adapter == nil || !bounded(adapter.Kind(), maxText) {
			return nil, validationFailure("adapter_registration")
		}
		if _, exists := adapters[adapter.Kind()]; exists {
			return nil, validationFailure("duplicate_adapter_kind")
		}
		adapters[adapter.Kind()] = adapter
	}
	qualifications := make(map[string]CredentialQualification, len(defaultCredentialClassQualification))
	for class, qualification := range defaultCredentialClassQualification {
		qualifications[class] = qualification
	}
	for class, qualification := range options.Qualifications {

		if !bounded(class, maxText) || !validQualification(qualification) {
			return nil, validationFailure("qualification_registration")
		}
		qualifications[class] = qualification
	}
	return &Authority{ledger: options.Ledger, log: logger.With(seam.LogKeyModule, string(seam.ModuleCredential)), clock: clock, fingerprintKey: options.FingerprintKey, configValidator: options.ConfigValidator, adapters: adapters, qualifications: qualifications}, nil
}

func (a *Authority) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	return nil
}

func (a *Authority) beginWrite(ctx context.Context) (*ledger.WriteTx, error) {
	a.mu.RLock()
	closed := a.closed
	a.mu.RUnlock()
	if closed {
		return nil, unavailableFailure("authority_closed")
	}
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return nil, storageFailure("begin_write")
	}
	return tx, nil
}

func (a *Authority) beginRead(ctx context.Context) (*ledger.ReadTx, error) {
	a.mu.RLock()
	closed := a.closed
	a.mu.RUnlock()
	if closed {
		return nil, unavailableFailure("authority_closed")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return nil, storageFailure("begin_read")
	}
	return tx, nil
}

func (a *Authority) validateConfig(ctx context.Context, tx *ledger.WriteTx, request ConfigValidationRequest) error {
	if request.ConfigRevision.IsZero() {
		return holdError("HOLD-CREDENTIAL-CONFIG-AUTHORITY-001", "obtain an activated ConfigAuthority revision before mutating credential authority state", "config revision is required")
	}
	if err := a.configValidator(ctx, tx, request); err != nil {
		return holdError("HOLD-CREDENTIAL-CONFIG-AUTHORITY-001", "reconcile the candidate with the trusted ConfigAuthority snapshot", "trusted configuration validation did not qualify this mutation")
	}
	return nil
}

func (a *Authority) receipt(action, command string, revision seam.ConfigRevision, now time.Time) Receipt {
	return Receipt{ReceiptID: string(seam.NewOpaqueID()), Action: action, CommandID: command, ConfigRevision: revision.String(), CreatedAt: now.UTC(), Redaction: seam.StandardRedaction()}
}

func (a *Authority) logReceipt(receipt Receipt) {
	if a == nil || a.log == nil {
		return
	}
	a.log.Info("credential authority receipt", "receipt", true,
		"action", safeLogID(receipt.Action), "receipt_id", safeLogID(receipt.ReceiptID), "command_id", safeLogID(receipt.CommandID),
		"source_id", safeLogID(receipt.SourceID), "credential_reference_id", safeLogID(receipt.ReferenceID), "account_id", safeLogID(receipt.AccountID),
		"route_instance_id", safeLogID(receipt.RouteInstanceID), "route_type_id", safeLogID(receipt.RouteTypeID),
		"config_revision", safeLogID(receipt.ConfigRevision), "source_revision", receipt.SourceRevision, "reference_revision", receipt.ReferenceRevision,
		"resolver_revision", receipt.ResolverRevision, "grant_revision", receipt.GrantRevision, "generation", receipt.Generation,
		"outcome", safeLogID(receipt.Outcome), "hold_id", safeLogID(receipt.HoldID))
}

func safeLogID(value string) string {
	if value == "" {
		return ""
	}
	if bounded(value, maxText) {
		return value
	}
	return "<redacted>"
}

func digestRequest(action string, request any) (string, error) {
	canonical, err := canonicalRequest(action, request)
	if err != nil {
		return "", validationFailure("request_digest")
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}

func canonicalRequest(action string, request any) ([]byte, error) {
	// JSON structs are deterministic; grants are sorted in a shallow copy so
	// semantically identical grant sets replay the same command digest.
	if value, ok := request.(RegisterReferenceRequest); ok {
		value.Grants = append([]Grant(nil), value.Grants...)
		sort.Slice(value.Grants, func(i, j int) bool {
			a, b := value.Grants[i], value.Grants[j]
			if a.RouteInstanceID != b.RouteInstanceID {
				return a.RouteInstanceID < b.RouteInstanceID
			}
			return a.Mode < b.Mode
		})
		return json.Marshal(struct {
			Action  string                   `json:"action"`
			Request RegisterReferenceRequest `json:"request"`
		}{action, value})
	}
	return json.Marshal(struct {
		Action  string `json:"action"`
		Request any    `json:"request"`
	}{action, request})
}
