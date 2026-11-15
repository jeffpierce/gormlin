package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type ownedActivationLogProbe struct {
	gate    *sync.Mutex
	blocked bool
	calls   int
}

func TestStandaloneChildActivationNotifications(t *testing.T) {
	for _, owned := range []bool{false, true} {
		name := "ordinary"
		if owned {
			name = "owned"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, child, parent := rehomeFixture(t)
			var gate sync.Mutex
			blocked := false
			identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "fixture", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
			producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error {
				if !gate.TryLock() {
					blocked = true
				} else {
					gate.Unlock()
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error {
				if !gate.TryLock() {
					blocked = true
				} else {
					gate.Unlock()
				}
				return nil
			})
			probe := &ownedActivationLogProbe{gate: &gate}
			s.log = slog.New(probe)
			binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
			cmd := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: child.StandingAgentID, Binding: binding, Title: "Fixture child", Input: seam.TextContent("fixture")}
			_, raw, err := canonicalizeChildCommand(cmd)
			if err != nil {
				t.Fatal(err)
			}
			var canonical canonicalChildCommand
			if err = json.Unmarshal(raw, &canonical); err != nil {
				t.Fatal(err)
			}
			admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: seam.NewOpaqueID(), CommandID: cmd.CommandID, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: child, Binding: binding, CreatedAt: time.Now().UTC()}
			enroll := seam.WorkExecutionEnroll{WorkOriginID: admission.WorkOriginID, ProducerRevision: 1, ExpectedConfigRevision: 1, ParentBinding: &binding}
			if err = s.saveChildOrigin(childOriginRecord{Admission: admission, Command: canonical, Delivery: &enroll}); err != nil {
				t.Fatal(err)
			}
			activate := func(publish func() error) error { gate.Lock(); defer gate.Unlock(); return publish() }
			if owned {
				err = s.finishOwnedChild(ctx, producer, cmd, admission, ChildAdmissionOwner{Retain: func(seam.ChildAdmission) error { return nil }, Activate: activate}, &binding, nil)
			} else {
				err = s.finishOrdinaryChildAdmission(ctx, producer, admission, []seam.WorkExecutionEnroll{enroll}, &ChildAdmissionCommitHook{Activate: func(_ context.Context, _ seam.ChildAdmission, publish func() error) error { return activate(publish) }})
			}
			if err != nil || blocked || probe.blocked || probe.calls != 1 {
				t.Fatalf("err=%v validatorBlocked=%v loggerBlocked=%v diagnostics=%d", err, blocked, probe.blocked, probe.calls)
			}
		})
	}
}

func (p *ownedActivationLogProbe) Enabled(context.Context, slog.Level) bool { return true }
func (p *ownedActivationLogProbe) WithAttrs([]slog.Attr) slog.Handler       { return p }
func (p *ownedActivationLogProbe) WithGroup(string) slog.Handler            { return p }
func (p *ownedActivationLogProbe) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "conversation.work.execution_enrollment_prepared" {
		p.calls++
		if !p.gate.TryLock() {
			p.blocked = true
		} else {
			p.gate.Unlock()
		}
	}
	return nil
}

func TestOwnedChildActivationDefersCallbacksAndKeepsExactFailure(t *testing.T) {
	for _, mode := range []string{"publish", "refuse", "panic", "panic_after_publish"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, parent, _ := rehomeFixture(t)
			old := hub.standingAuthority()
			hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
			t.Cleanup(func() { hub.setAuthority(old) })
			var gate sync.Mutex
			validatorBlocked := false
			identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "fixture", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
			producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error {
				if !gate.TryLock() {
					validatorBlocked = true
				} else {
					gate.Unlock()
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error {
				if !gate.TryLock() {
					validatorBlocked = true
				} else {
					gate.Unlock()
				}
				return nil
			})
			probe := &ownedActivationLogProbe{gate: &gate}
			s.log = slog.New(probe)
			binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
			command := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: seam.StandingAgentID, Binding: binding, Title: "Fixture child", Input: seam.TextContent("fixture")}
			prepared, err := prepareChildAdmission(command)
			if err != nil {
				t.Fatal(err)
			}
			var retained seam.ChildAdmission
			refused := errors.New("synthetic activation refusal")
			prepared.owner = &ChildAdmissionOwner{Retain: func(c seam.ChildAdmission) error { retained = c; return nil }, Activate: func(publish func() error) error {
				gate.Lock()
				defer gate.Unlock()
				if mode == "refuse" {
					return refused
				}
				if mode == "panic" {
					panic("synthetic activation panic")
				}
				if mode == "panic_after_publish" {
					if err := publish(); err != nil {
						return err
					}
					panic("synthetic post-publication panic")
				}
				return publish()
			}}
			var outcome seam.ChildAdmission
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				outcome, err = s.admitChildPrepared(ctx, producer, prepared, &binding, nil)
			}()
			if retained.WorkOriginID == "" {
				t.Fatal("owner did not retain exact child")
			}
			work.mu.Lock()
			enrolled, exists := work.enrollments[retained.WorkOriginID]
			work.mu.Unlock()
			if validatorBlocked || probe.blocked {
				t.Fatal("producer, selection or diagnostic callback ran under activation")
			}
			switch mode {
			case "publish":
				if err != nil || recovered != nil || !exists || outcome.WorkOriginID != retained.WorkOriginID || enrolled.enrollment.Command.WorkOriginID != retained.WorkOriginID || probe.calls != 1 {
					t.Fatalf("publish err=%v panic=%v exists=%v diagnostics=%d", err, recovered, exists, probe.calls)
				}
			case "refuse":
				if !errors.Is(err, refused) || recovered != nil || exists {
					t.Fatalf("refusal err=%v panic=%v exists=%v", err, recovered, exists)
				}
			case "panic":
				if recovered != "synthetic activation panic" || exists {
					t.Fatalf("panic=%v exists=%v", recovered, exists)
				}
			case "panic_after_publish":
				if recovered != "synthetic post-publication panic" || !exists || enrolled.enrollment.Command.WorkOriginID != retained.WorkOriginID || probe.calls != 1 {
					t.Fatalf("post-publication panic=%v exists=%v diagnostics=%d", recovered, exists, probe.calls)
				}
			}
			if mode != "publish" {
				job, _, readErr := s.homes.Jobs.ReadRetained(string(retained.WorkOriginID))
				if readErr != nil {
					t.Fatalf("retained child missing: %v", readErr)
				}
				var saved childOriginRecord
				if json.Unmarshal(job.Body, &saved) != nil || !reflect.DeepEqual(saved.Admission, retained) {
					t.Fatal("retained child identity changed")
				}
			}
		})
	}
}
