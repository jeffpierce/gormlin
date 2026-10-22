package credentialauthority

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type SubjectNamespace string

const NamespaceOpenAIChatGPTAccount SubjectNamespace = seam.CodexSubjectNamespace
const NamespaceOllamaAccount SubjectNamespace = "ollama.account"

func (n SubjectNamespace) valid() bool {
	return n == NamespaceOpenAIChatGPTAccount || n == NamespaceOllamaAccount
}

type ObservedSubject struct {
	Namespace SubjectNamespace
	value     string
}

func (s ObservedSubject) valid() bool {
	return s.Namespace.valid() && s.value != "" && len(s.value) <= 256 && utf8.ValidString(s.value) && strings.IndexFunc(s.value, unicode.IsControl) < 0
}

func NewObservedSubject(namespace SubjectNamespace, value string) (ObservedSubject, error) {
	if !(ObservedSubject{Namespace: namespace, value: value}).valid() {
		return ObservedSubject{}, validationFailure("subject_shape")
	}
	return ObservedSubject{Namespace: namespace, value: value}, nil
}
func (s ObservedSubject) Equal(other ObservedSubject) bool {
	return s.Namespace == other.Namespace && s.value == other.value
}
func (s ObservedSubject) String() string   { return "credentialauthority.ObservedSubject{redacted}" }
func (s ObservedSubject) GoString() string { return s.String() }
func (s ObservedSubject) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Namespace    SubjectNamespace
		ValuePresent bool
	}{s.Namespace, s.value != ""})
}

type SubjectPinMode uint8

const (
	MatchExisting SubjectPinMode = iota + 1
	PinInitial
)

type SubjectPinIntent struct {
	CommandID        string
	AccountID        string
	Namespace        SubjectNamespace
	ExpectedRevision int64
	Mode             SubjectPinMode
}
type SubjectPinCoordinate struct {
	PinID       string
	PinRevision int64
}
type ActivationBatch struct {
	ConfigRevision seam.ConfigRevision
	Plans          []ActivationPlan
	SubjectIntents []SubjectPinIntent
}

func NormalizeSubjectPinIntents(input []SubjectPinIntent) ([]SubjectPinIntent, error) {
	out := append([]SubjectPinIntent(nil), input...)
	for _, in := range out {
		if !bounded(in.CommandID, maxText) || !bounded(in.AccountID, maxText) || !in.Namespace.valid() || in.ExpectedRevision < 0 || (in.Mode != MatchExisting && in.Mode != PinInitial) {
			return nil, validationFailure("subject_intent_shape")
		}
		if in.Mode == MatchExisting && in.ExpectedRevision == 0 || in.Mode == PinInitial && in.ExpectedRevision != 0 {
			return nil, conflictFailure("subject_intent_revision")
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AccountID != out[j].AccountID {
			return out[i].AccountID < out[j].AccountID
		}
		return out[i].Namespace < out[j].Namespace
	})
	for i := 1; i < len(out); i++ {
		if out[i-1].AccountID == out[i].AccountID && out[i-1].Namespace == out[i].Namespace {
			return nil, conflictFailure("subject_intent_duplicate")
		}
	}
	return out, nil
}

type SubjectApplyState string

const (
	SubjectOpen      SubjectApplyState = "open"
	SubjectQualified SubjectApplyState = "qualified"
	SubjectApplied   SubjectApplyState = "applied"
	SubjectCommitted SubjectApplyState = "committed"
	SubjectUnknown   SubjectApplyState = "unknown"
	SubjectDiscarded SubjectApplyState = "discarded"
)

type subjectPin struct {
	Coordinate SubjectPinCoordinate
	Intent     SubjectPinIntent
	Subject    ObservedSubject
	Entries    []subjectObservation
	Existing   bool
}
type subjectObservation struct {
	AccountID, ReferenceID, SourceID string
	SourceRevision                   int64
	ConfigRevision, CommandID        string
}
type PreparedActivationBatch struct {
	mu                  sync.Mutex
	authority           *Authority
	credentials         []*PreparedCredential
	pins                []subjectPin
	state               SubjectApplyState
	requiresAtomicApply bool
	appliedTx           *ledger.WriteTx
	readbackAuthorized  bool
	readbackCommitted   bool
}

func (b *PreparedActivationBatch) String() string {
	return "credentialauthority.PreparedActivationBatch{redacted}"
}
func (b *PreparedActivationBatch) GoString() string { return b.String() }
func (b *PreparedActivationBatch) MarshalJSON() ([]byte, error) {
	if b == nil {
		return json.Marshal(nil)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return json.Marshal(struct {
		State                     SubjectApplyState
		CredentialCount, PinCount int
	}{b.state, len(b.credentials), len(b.pins)})
}
func (b *PreparedActivationBatch) Credentials() []*PreparedCredential {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*PreparedCredential(nil), b.credentials...)
}
func (b *PreparedActivationBatch) MarkCommitUnknown() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == SubjectCommitted || b.state == SubjectDiscarded {
		return
	}
	b.state = SubjectUnknown
	b.readbackAuthorized = false
	b.readbackCommitted = false
	for _, p := range b.credentials {
		p.mu.Lock()
		p.state = preparedUnknown
		p.mu.Unlock()
	}
}
func (b *PreparedActivationBatch) MarkCommitted() error {
	if b == nil {
		return validationFailure("subject_batch_missing")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != SubjectApplied && b.state != SubjectUnknown {
		return conflictFailure("subject_batch_state")
	}
	if b.state == SubjectUnknown && !b.readbackAuthorized {
		return conflictFailure("subject_commit_readback_required")
	}
	if b.state == SubjectUnknown && !b.readbackCommitted {
		return conflictFailure("subject_commit_readback_not_committed")
	}
	b.state = SubjectCommitted
	b.readbackAuthorized = false
	b.appliedTx = nil
	for _, p := range b.credentials {
		p.mu.Lock()
		p.state = preparedCommitted
		p.mu.Unlock()
	}
	return nil
}
func (b *PreparedActivationBatch) Discard() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == SubjectCommitted || b.state == SubjectDiscarded {
		return
	}
	if b.state == SubjectUnknown && (!b.readbackAuthorized || b.readbackCommitted) {
		return
	}
	b.state = SubjectDiscarded
	b.readbackAuthorized = false
	b.appliedTx = nil
	for _, p := range b.credentials {
		p.mu.Lock()
		if p.state != preparedCommitted {
			wipeFingerprintInput(p.observed.PrivateFingerprintInput)
			p.observed.PrivateFingerprintInput = nil
			p.observed.Handle = nil
			p.bindingHandle = nil
			p.state = preparedDiscarded
		}
		p.mu.Unlock()
	}
}
func (b *PreparedActivationBatch) qualified() bool { return b != nil && b.state == SubjectQualified }
func subjectKey(account string, namespace SubjectNamespace) string {
	return account + "\x00" + string(namespace)
}
func (b *PreparedActivationBatch) pinFor(account string, namespace SubjectNamespace) *subjectPin {
	for i := range b.pins {
		if b.pins[i].Intent.AccountID == account && b.pins[i].Intent.Namespace == namespace {
			return &b.pins[i]
		}
	}
	return nil
}
func (b *PreparedActivationBatch) validateOwner(a *Authority) error {
	if b == nil || b.authority != a {
		return conflictFailure("subject_batch_authority")
	}
	return nil
}

func subjectHold(message string) error {
	return prepareHold("HOLD-CREDENTIAL-SUBJECT-001", HoldCauseCredentialHold, message)
}
