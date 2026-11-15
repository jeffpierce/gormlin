package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/loginenv"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) registerDiagnostics() error {
	if w.d.diagnostics == nil {
		return nil
	}
	if err := w.d.diagnostics.RegisterMetrics(w.readDiagnosticMetrics); err != nil {
		return err
	}
	if err := w.d.diagnostics.RegisterComponents(w.readDiagnosticComponents); err != nil {
		return err
	}
	if err := w.d.diagnostics.RegisterToolFaces(w.readDiagnosticToolFaces); err != nil {
		return err
	}
	return w.d.diagnostics.RegisterHostTasks(w.readDiagnosticHostTasks)
}

func (w *windowStartup) readDiagnosticMetrics(ctx context.Context) (seam.HostMetricsDiagnostics, error) {
	out := seam.HostMetricsDiagnostics{BridgeQueues: w.lanes.Depths(), StartupQueueDepth: w.gate.Depth()}
	w.mu.RLock()
	normal := w.normal
	if !w.published {
		normal = nil
	}
	w.mu.RUnlock()
	if normal != nil {
		observed, err := normal.authority.Diagnostic(ctx)
		if err != nil {
			return seam.HostMetricsDiagnostics{}, err
		}
		out.MessageQueues = observed.QueueDepths
		if operation := observed.LastOperation; operation != nil {
			out.LastOperation = &seam.HostLastOperation{OperationID: operation.OperationID, TraceID: operation.TraceID,
				CommandID: operation.CommandID, Outcome: operation.Outcome, StartedAt: operation.StartedAt,
				TerminalAt: operation.TerminalAt, LastStreamSequence: operation.LastStreamSequence, ErrorCode: operation.ErrorCode}
		}
	}
	return out, nil
}

func (w *windowStartup) readDiagnosticComponents(ctx context.Context) (seam.HostComponentsDiagnostics, error) {
	if err := ctx.Err(); err != nil {
		return seam.HostComponentsDiagnostics{}, err
	}
	snapshot := w.d.configAuthority.Current()
	out := seam.HostComponentsDiagnostics{ConfigurationRevision: snapshot.Revision, Startup: w.startup.Status(),
		DebugModules: snapshot.Config.DebugModules, LoggingLevel: snapshot.Config.LoggingLevel}
	if w.d.environment != nil {
		login := loginEnvironmentWire(w.d.environment.Status())
		out.LoginEnvironment = &login
	}
	w.mu.RLock()
	providers := w.providers
	normal := w.normal
	if !w.published {
		normal = nil
	}
	w.mu.RUnlock()
	if providers == nil {
		out.Providers = seam.HostProvidersDiagnostics{State: seam.HostProvidersStarting, Cause: w.startup.Status().Cause}
		return out, nil
	}
	observed := providers.Runtime.Diagnostics()
	runtime := &seam.HostProviderRuntime{ConfigurationRevision: observed.ActiveRevision, Closed: observed.Closed,
		PublicationPending: observed.Held, CandidateCount: observed.CandidateCount, ResourceCount: observed.ResourceCount,
		Resources:         make([]seam.HostProviderResource, 0, len(observed.Resources)),
		UnavailableRoutes: make([]seam.HostUnavailableRoute, 0, len(observed.Unavailable))}
	for _, resource := range observed.Resources {
		runtime.Resources = append(runtime.Resources, seam.HostProviderResource{RouteInstanceID: resource.RouteInstanceID,
			Generation: resource.Generation, Active: resource.Active, State: resource.Status,
			CandidatePins: resource.CandidatePins, LeaseCount: resource.LeaseCount, RetirementCause: resource.RetirementErrorType})
	}
	for _, route := range observed.Unavailable {
		runtime.UnavailableRoutes = append(runtime.UnavailableRoutes, seam.HostUnavailableRoute{RouteInstanceID: route.RouteInstanceID,
			AccountID: route.AccountID, RouteTypeID: route.RouteTypeID, Generation: route.Generation, Stage: route.Stage,
			Cause: route.Cause, ValidationRule: route.ValidationRule, Message: route.Message, CommandID: route.CommandID, ObservedAt: route.ObservedAt})
	}
	out.Providers = seam.HostProvidersDiagnostics{State: seam.HostProvidersRunning, Runtime: runtime}
	discovered := w.readDiagnosticCredentialSources(normal, providers, &out)
	out.Codex = &seam.HostCodexDiagnostics{Executables: providers.NativeExecutables(), Observations: providers.NativeBinaryDiagnostics(discovered)}
	if resolutions, err := providers.Credentials.ReadResolverDiagnostics(ctx); err == nil {
		out.CredentialResolvers = resolutions
	} else {
		failure := diagnosticObservationError(err)
		out.CredentialResolversError = &failure
	}
	return out, nil
}

func (w *windowStartup) readDiagnosticHostTasks(ctx context.Context) (seam.HostTasksDiagnostics, error) {
	jobs, err := w.jobs.ReadActiveCommandJobs(ctx)
	if err != nil {
		return seam.HostTasksDiagnostics{}, err
	}
	return seam.HostTasksDiagnostics{CommandJobs: seam.HostCommandJobsFrom(jobs), Startup: w.startup.Status()}, nil
}

func loginEnvironmentWire(status loginenv.Status) seam.HostLoginEnvironment {
	return seam.HostLoginEnvironment{State: status.State, Shell: status.Shell, Cause: status.Cause, ExitCode: status.ExitCode,
		InitialWaitExpired: status.InitialWaitExpired, Late: status.Late, Added: status.Added,
		PathEntriesAdded: status.PathEntriesAdded, CredentialNames: status.CredentialNames, ElapsedMS: status.Elapsed.Milliseconds()}
}
