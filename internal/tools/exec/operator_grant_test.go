package exec

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestOperatorGrantLaunchCheckKeepsHostGrantButNotToolLifetime(t *testing.T) {
	grant := &seam.OperatorGrantSnapshot{PrincipalID: "operator", ConversationID: "conversation",
		StandingAgentID: "parent", PermissionCeiling: seam.PermissionTierProject,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: seam.ConfigRevisionString("1")}}
	want := errors.New("test: permission revoked")
	ctx, stop := context.WithCancel(context.Background())
	ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{
		OperatorGrant: grant,
		CheckOperatorGrant: func(launchCtx context.Context, retained *seam.OperatorGrantSnapshot) error {
			if launchCtx.Err() != nil || retained == grant || retained.PrincipalID != "operator" ||
				retained.PermissionCeiling != seam.PermissionTierProject {
				t.Fatalf("launch context/grant: %v %+v", launchCtx.Err(), retained)
			}
			return want
		},
	})
	check := operatorGrantBeforeLaunch(ctx)
	if check == nil {
		t.Fatal("host grant was dropped")
	}
	stop() // Background admission's tool lifetime is no longer the launch lifetime.
	grant.PermissionCeiling = seam.PermissionTierFull
	launch, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := check(launch); !errors.Is(err, want) {
		t.Fatalf("launch check: %v", err)
	}
}

func TestDirectExecRechecksTheActionPermissionBeforeLaunch(t *testing.T) {
	want := errors.New("test: permission revoked")
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		RecheckActionPermission: func(context.Context) error { return want },
	})
	// A missing executable proves any accidental native launch attempt follows
	// a different result path; no real command needs to run.
	_, err := (&Tool{}).runPrepared(ctx, Params{}, Prepared{Spec: seam.JobProcessSpec{Executable: "test-executable-does-not-exist"}})
	if !errors.Is(err, want) {
		t.Fatalf("launch did not stop at permission check: %v", err)
	}
}

type grantCheckingJobs struct {
	seam.CommandJobs
	seam.ForegroundCommandJobs
}

func (grantCheckingJobs) Start(_ context.Context, _ seam.JobStartIntent, spec seam.JobProcessSpec) (seam.JobAdmission, error) {
	return seam.JobAdmission{}, runJobLaunchCheck(spec)
}

func (grantCheckingJobs) StartForeground(_, _ context.Context, _ seam.JobStartIntent, spec seam.JobProcessSpec, _ seam.JobForegroundIntent) (seam.JobForegroundAdmission, error) {
	return seam.JobForegroundAdmission{}, runJobLaunchCheck(spec)
}

func runJobLaunchCheck(spec seam.JobProcessSpec) error {
	if spec.BeforeLaunch == nil {
		return errors.New("missing host check")
	}
	return spec.BeforeLaunch(context.Background())
}

func TestBothExecJobPathsHandOffTheActionCheck(t *testing.T) {
	want := errors.New("test: permission revoked")
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		RecheckActionPermission: func(context.Context) error { return want },
	})
	jobs := grantCheckingJobs{}
	if _, err := startBackground(ctx, jobs, seam.JobProducer{}, Params{}, Prepared{}); !errors.Is(err, want) {
		t.Errorf("background grant handoff = %v", err)
	}
	if _, err := runForeground(ctx, jobs, jobs, seam.JobProducer{}, seam.JobParent{}, tools.ToolCall{}, Params{}, Prepared{}, nil); !errors.Is(err, want) {
		t.Errorf("foreground grant handoff = %v", err)
	}
}

func TestForegroundGrantRefusalReportsNoProcessEffect(t *testing.T) {
	observation := seam.JobForegroundResult{Status: seam.JobStatus{
		Job: seam.JobRecord{State: seam.JobTerminal, Outcome: seam.JobFailed, ReasonCode: seam.JobOperatorGrantRefusedBeforeLaunch},
	}}
	failure := foregroundFailure(observation)
	if failure == nil || failure.Kind != tools.FailureRefused || failure.Effect != seam.EffectNone {
		t.Fatalf("failure = %+v, want a refusal with no command effect", failure)
	}
}
