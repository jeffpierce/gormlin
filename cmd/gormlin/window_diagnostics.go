package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) registerDiagnostics() error {
	if w.d.diagnostics == nil {
		return nil
	}
	readers := []struct {
		name seam.HostDiagnosticsSection
		read func(context.Context) (any, error)
	}{
		{seam.DiagnosticsMetrics, w.readDiagnosticMetrics},
		{seam.DiagnosticsComponents, w.readDiagnosticComponents},
		{seam.DiagnosticsHostTasks, w.readDiagnosticHostTasks},
	}
	for _, reader := range readers {
		if err := w.d.diagnostics.RegisterSection(reader.name, reader.read); err != nil {
			return err
		}
	}
	return nil
}

func (w *windowStartup) readDiagnosticMetrics(ctx context.Context) (any, error) {
	out := map[string]any{"bridge_queues": w.lanes.Depths(), "startup_queue_depth": w.gate.Depth()}
	w.mu.RLock()
	normal := w.normal
	w.mu.RUnlock()
	if normal != nil {
		observed, err := normal.authority.Diagnostic(ctx)
		if err != nil {
			return nil, err
		}
		out["message_queues"] = observed.QueueDepths
		if operation := observed.LastOperation; operation != nil {
			out["last_operation"] = map[string]any{"operation_id": operation.OperationID, "trace_id": operation.TraceID,
				"command_id": operation.CommandID, "outcome": operation.Outcome, "started_at": operation.StartedAt,
				"terminal_at": operation.TerminalAt, "last_stream_sequence": operation.LastStreamSequence, "error_code": operation.ErrorCode}
		}
	}
	return out, nil
}

func (w *windowStartup) readDiagnosticComponents(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot := w.d.configAuthority.Current()
	out := map[string]any{"configuration_revision": snapshot.Revision, "startup": w.startup.Status(),
		"debug_modules": snapshot.Config.DebugModules, "logging_level": snapshot.Config.LoggingLevel}
	if w.d.environment != nil {
		out["login_environment"] = w.d.environment.Status()
	}
	w.mu.RLock()
	providers := w.providers
	normal := w.normal
	w.mu.RUnlock()
	if providers == nil {
		out["providers"] = map[string]any{"state": "starting", "cause": w.startup.Status().Cause}
	} else {
		observed := providers.Runtime.Diagnostics()
		resources := make([]map[string]any, 0, len(observed.Resources))
		for _, resource := range observed.Resources {
			resources = append(resources, map[string]any{"route_instance_id": resource.RouteInstanceID,
				"generation": resource.Generation, "active": resource.Active, "state": resource.Status,
				"candidate_pins": resource.CandidatePins, "lease_count": resource.LeaseCount,
				"retirement_cause": resource.RetirementErrorType})
		}
		out["providers"] = map[string]any{"configuration_revision": observed.ActiveRevision,
			"closed": observed.Closed, "publication_pending": observed.Held,
			"candidate_count": observed.CandidateCount, "resource_count": observed.ResourceCount,
			"resources": resources, "unavailable_routes": observed.Unavailable}
		discovered := w.readDiagnosticCredentialSources(normal, providers, out)
		out["codex"] = map[string]any{"executables": providers.NativeExecutables(), "observations": providers.NativeBinaryDiagnostics(discovered)}
		if resolutions, err := providers.Credentials.ReadResolverDiagnostics(ctx); err == nil {
			out["credential_resolvers"] = resolutions
		} else {
			out["credential_resolvers_error"] = diagnosticObservationError(err)
		}
	}
	return out, nil
}

func (w *windowStartup) readDiagnosticHostTasks(ctx context.Context) (any, error) {
	jobs, err := w.jobs.ReadActiveCommandJobs(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"command_jobs": jobs, "startup": w.startup.Status()}, nil
}
