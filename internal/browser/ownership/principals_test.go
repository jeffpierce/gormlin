package ownership_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func passthroughNative(context.Context, string) error { return nil }

// A bound Discord surface shares the host's accepted principal and opens its
// own host endpoint, exactly as the GUI surface does.
func discordSurface(gui seam.SurfaceEndpoint) (seam.SurfaceEndpoint, seam.BrowserActor) {
	e := seam.SurfaceEndpoint{EndpointID: "discord-endpoint", Generation: 1, PrincipalID: gui.PrincipalID, HostID: "discord-host"}
	actor := seam.BrowserActor{OperationID: "discord-operation", ConversationID: "conversation", StandingAgentID: "agent",
		PrincipalID: e.PrincipalID, HostID: e.HostID, EndpointID: e.EndpointID, EndpointGeneration: e.Generation,
		AttachmentID: "discord-attachment", AttachmentRevision: 1, AcceptedAt: time.Now().UTC()}
	return e, actor
}

func awaitState(t *testing.T, a *ownership.Authority, state, cause string) seam.BrowserOwnership {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		s := a.Snapshot()
		if s.State == state && s.Cause == cause {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("ownership never settled at %s/%s: %+v", state, cause, s)
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// browser-ownership.v1 requires Discord's bound path to be an EQUAL ownership
// principal. An unregistered surface is refused with the same codes a foreign
// GUI endpoint gets; a registered one acquires, intervenes and is refused
// preemption on exactly the same terms.
func TestDiscordPrincipalHasEqualAdmission(t *testing.T) {
	a, l, gui, guiActor := authorityFixture(t, passthroughNative)
	discord, discordActor := discordSurface(gui)

	if _, err := a.Acquire(context.Background(), discordActor, make(chan struct{})); err == nil ||
		!strings.Contains(err.Error(), "principal_or_host_mismatch") {
		t.Fatalf("unregistered surface admitted or wrong refusal: %v", err)
	}
	human := a.Snapshot()
	err := a.Control("take_wheel", human.Revision, "", discord)
	var ce *ownership.ControlError
	if !errors.As(err, &ce) || ce.Validated || !strings.Contains(err.Error(), "endpoint_mismatch") {
		t.Fatalf("unregistered operator command validated: %#v", err)
	}

	if _, err = a.RegisterPrincipal(ownership.KindDiscord, discord); err != nil {
		t.Fatal(err)
	}
	if _, err = a.RegisterPrincipal(ownership.KindLocalGUI, discord); err == nil {
		t.Fatal("a second kind claimed a registered principal coordinate")
	}
	if _, err = a.WithdrawPrincipal(gui); err == nil {
		t.Fatal("the primary host operator endpoint was withdrawable")
	}

	lifetime := make(chan struct{})
	guard, err := a.Acquire(context.Background(), discordActor, lifetime)
	if err != nil {
		t.Fatalf("registered Discord surface refused: %v", err)
	}
	owned := a.Snapshot()
	if owned.State != "agent" || owned.Owner == nil || owned.Owner.HostID != discord.HostID {
		t.Fatalf("Discord operation did not own input: %+v", owned)
	}
	if guard() != nil {
		t.Fatal("admitted Discord lease has no valid guard")
	}
	if _, err = a.Acquire(context.Background(), guiActor, make(chan struct{})); err == nil ||
		!strings.Contains(err.Error(), "another operation owns input") {
		t.Fatalf("GUI operation preempted a live Discord lease: %v", err)
	}

	// The Discord operator intervenes through the same CAS and action set.
	if err = a.Control("stop_agent", owned.Revision, discordActor.OperationID, discord, func(_ seam.OpaqueID) { close(lifetime) }); err != nil {
		t.Fatalf("Discord operator intervention refused: %v", err)
	}
	if guard() == nil {
		t.Fatal("stop_agent did not revoke the Discord lease")
	}
	restored := a.Snapshot()
	if restored.State != "human" || restored.Owner != nil || restored.AutoAcquire {
		t.Fatalf("stop_agent did not settle human ownership: %+v", restored)
	}
	if receiptCount(t, l, "stop_agent") != 1 {
		t.Fatal("Discord intervention receipt missing")
	}
}

// A dropped ingress must not leave a phantom agent owner: input returns to the
// human with a durable receipt, and the withdrawn surface is refused again.
func TestWithdrawnSurfaceReleasesItsLease(t *testing.T) {
	a, l, gui, _ := authorityFixture(t, passthroughNative)
	discord, discordActor := discordSurface(gui)
	if _, err := a.RegisterPrincipal(ownership.KindDiscord, discord); err != nil {
		t.Fatal(err)
	}
	guard, err := a.Acquire(context.Background(), discordActor, make(chan struct{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.WithdrawPrincipal(discord); err != nil {
		t.Fatal(err)
	}
	settled := awaitState(t, a, "human", "owner_surface_withdrawn")
	if settled.Owner != nil || guard() == nil {
		t.Fatalf("withdrawn surface kept input: %+v", settled)
	}
	if receiptCount(t, l, "owner_surface_withdrawn") != 1 || receiptCount(t, l, "owner_surface_withdrawn_requested") != 1 {
		t.Fatal("withdrawal receipts missing")
	}
	if settled.Resumable {
		t.Fatal("a withdrawn surface was offered handback")
	}
	if _, err = a.Acquire(context.Background(), discordActor, make(chan struct{})); err == nil ||
		!strings.Contains(err.Error(), "principal_or_host_mismatch") {
		t.Fatalf("withdrawn surface reacquired input: %v", err)
	}
	if _, err = a.RegisterPrincipal(ownership.KindDiscord, discord); err != nil {
		t.Fatal(err)
	}
	if kinds := principalKinds(a); kinds != "local-gui,discord" {
		t.Fatalf("unexpected admitted surfaces: %s", kinds)
	}
}

func principalKinds(a *ownership.Authority) string {
	var kinds []string
	for _, p := range a.Principals() {
		kinds = append(kinds, p.Kind)
	}
	return strings.Join(kinds, ",")
}

// A grant from one admitted surface enables acquisition for operations accepted
// after it, whichever surface accepted them.
func TestGrantFromDiscordSurfaceAdmitsLaterOperations(t *testing.T) {
	a, _, gui, guiActor := authorityFixture(t, passthroughNative)
	discord, _ := discordSurface(gui)
	if _, err := a.RegisterPrincipal(ownership.KindDiscord, discord); err != nil {
		t.Fatal(err)
	}
	owner := a.Snapshot()
	if err := a.Control("take_wheel", owner.Revision, "", discord); err != nil {
		t.Fatal(err)
	}
	latched := a.Snapshot()
	if latched.AutoAcquire {
		t.Fatal("takeover did not latch automatic acquisition off")
	}
	if _, err := a.Acquire(context.Background(), guiActor, make(chan struct{})); err == nil {
		t.Fatal("a latched manual state admitted an operation")
	}
	if err := a.Control("allow_agent", latched.Revision, "", discord); err != nil {
		t.Fatalf("grant from the Discord surface refused: %v", err)
	}
	later := guiActor
	later.AcceptedAt = time.Now().UTC().Add(time.Second)
	if _, err := a.Acquire(context.Background(), later, make(chan struct{})); err != nil {
		t.Fatalf("operation accepted after the grant refused: %v", err)
	}
	if s := a.Snapshot(); s.State != "agent" {
		t.Fatalf("grant did not admit the later operation: %+v", s)
	}
}
