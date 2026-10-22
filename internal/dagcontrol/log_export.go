package dagcontrol

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) ExportDAGLog(ctx context.Context, command seam.DAGLogExportCommand) (seam.DAGLogExportReceipt, error) {
	if err := s.ctx.Err(); err != nil {
		return seam.DAGLogExportReceipt{}, err
	}
	call, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer func() { stop(); cancel() }()
	return s.cfg.Store.ExportDAGLog(call, command)
}

var _ seam.DAGLogExporter = (*Service)(nil)
