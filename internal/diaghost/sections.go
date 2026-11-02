package diaghost

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// sectionFill reads one live host-owned projection into its typed field of the
// reply. A returned error becomes that section's entry in SectionErrors.
type sectionFill func(context.Context, *seam.HostDiagnosticsReply) error

// register attaches one section owner. It stores only the reader; the
// provider/config/queue authorities remain owned by their packages. A nil
// reader or an already-owned section is refused.
func register[T any](s *Service, name seam.HostDiagnosticsSection, read func(context.Context) (T, error),
	set func(*seam.HostDiagnosticsReply, *T)) error {
	if !validSection(name) || read == nil {
		return fmt.Errorf("invalid diagnostics section %q", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.sections[name]; exists {
		return fmt.Errorf("diagnostics section %q already has an owner", name)
	}
	s.sections[name] = func(ctx context.Context, reply *seam.HostDiagnosticsReply) error {
		value, err := read(ctx)
		if err != nil {
			return err
		}
		set(reply, &value)
		return nil
	}
	return nil
}

func (s *Service) RegisterSession(read func(context.Context) (seam.HostSessionDiagnostics, error)) error {
	return register(s, seam.DiagnosticsSession, read, func(r *seam.HostDiagnosticsReply, v *seam.HostSessionDiagnostics) { r.Session = v })
}

func (s *Service) RegisterBuild(read func(context.Context) (seam.BuildIdentity, error)) error {
	return register(s, seam.DiagnosticsBuild, read, func(r *seam.HostDiagnosticsReply, v *seam.BuildIdentity) { r.Build = v })
}

func (s *Service) RegisterMetrics(read func(context.Context) (seam.HostMetricsDiagnostics, error)) error {
	return register(s, seam.DiagnosticsMetrics, read, func(r *seam.HostDiagnosticsReply, v *seam.HostMetricsDiagnostics) { r.Metrics = v })
}

func (s *Service) RegisterComponents(read func(context.Context) (seam.HostComponentsDiagnostics, error)) error {
	return register(s, seam.DiagnosticsComponents, read, func(r *seam.HostDiagnosticsReply, v *seam.HostComponentsDiagnostics) { r.Components = v })
}

func (s *Service) RegisterHostTasks(read func(context.Context) (seam.HostTasksDiagnostics, error)) error {
	return register(s, seam.DiagnosticsHostTasks, read, func(r *seam.HostDiagnosticsReply, v *seam.HostTasksDiagnostics) { r.HostTasks = v })
}

func (s *Service) RegisterToolFaces(read func(context.Context) (seam.HostToolFacesDiagnostics, error)) error {
	return register(s, seam.DiagnosticsToolFaces, read, func(r *seam.HostDiagnosticsReply, v *seam.HostToolFacesDiagnostics) { r.ToolFaces = v })
}

func (s *Service) RegisterStorage(read func(context.Context) (seam.HostStorageDiagnostics, error)) error {
	return register(s, seam.DiagnosticsStorage, read, func(r *seam.HostDiagnosticsReply, v *seam.HostStorageDiagnostics) { r.Storage = v })
}

func (s *Service) RegisterConfigFile(read func(context.Context) (seam.HostConfigFileDiagnostics, error)) error {
	return register(s, seam.DiagnosticsConfigFile, read, func(r *seam.HostDiagnosticsReply, v *seam.HostConfigFileDiagnostics) { r.ConfigFile = v })
}
