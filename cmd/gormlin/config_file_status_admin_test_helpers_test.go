package main

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func configFileAdminService(t *testing.T, board *configFileStatusBoard) *diaghost.Service {
	t.Helper()
	service := diaghost.New(diag.NewRing(), "test-session", "")
	if err := service.RegisterConfigFile(func(context.Context) (seam.HostConfigFileDiagnostics, error) {
		return board.Current(), nil
	}); err != nil {
		t.Fatal(err)
	}
	return service
}

func readConfigFileAdminRow(t *testing.T, service *diaghost.Service) seam.HostConfigFileDiagnostics {
	t.Helper()
	got, err := configFileAdminRow(service)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func configFileAdminRow(service *diaghost.Service) (seam.HostConfigFileDiagnostics, error) {
	reply, err := service.ReadHostDiagnostics(context.Background(), seam.HostDiagnosticsRequest{
		Sections: []seam.HostDiagnosticsSection{seam.DiagnosticsConfigFile},
	})
	if err != nil {
		return seam.HostConfigFileDiagnostics{}, err
	}
	if reply.ConfigFile == nil {
		return seam.HostConfigFileDiagnostics{}, errors.New("Admin diagnostics route omitted config-file status")
	}
	return *reply.ConfigFile, nil
}
