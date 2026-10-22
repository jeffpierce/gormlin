package main

// palace_route_writer.go — W-native; no quarry provenance.
//
// The bridge routes (Memory Bank, Admin, backup, index, maintenance) reach the
// Palace Store with a request context that no tool dispatch ever stamped. The
// contract (docs/contracts/palace-face-access.md section 1) says a path with no
// tool context stamps its OWN route kind and leaves Principal empty: it never
// defaults to the prime and never borrows an agent's identity. These wrappers
// are that stamp, applied once where the bridge's Palace dependencies are
// assigned (palaceComposition.applyDeps), so internal/bridge stays unchanged.
//
// A context that already carries a stamp is left alone: the wrapper only names
// the route when nothing else did. Reads pass through untouched (the embedded
// interface).

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// routeWriterContext stamps ctx with the route's own kind unless a stamp is
// already present.
func routeWriterContext(ctx context.Context, kind string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := seam.WriterFrom(ctx); ok {
		return ctx
	}
	return seam.WithWriter(ctx, seam.WriterStamp{Kind: kind})
}

// stampRouteWriters wraps every bridge Palace WRITE dependency that is wired.
// A nil member stays nil, so the routes' own `deps.X == nil` capability checks
// still refuse an unwired surface instead of calling through a wrapper.
func stampRouteWriters(deps *bridge.Deps) {
	if deps == nil {
		return
	}
	if deps.Palace != nil {
		deps.Palace = routeStoreWriter{deps.Palace}
	}
	if deps.PalaceDatabaseCreator != nil {
		deps.PalaceDatabaseCreator = routeDatabaseCreator{deps.PalaceDatabaseCreator}
	}
	if deps.PalaceMemory != nil {
		deps.PalaceMemory = routeMemoryWriter{deps.PalaceMemory}
	}
	if deps.PalaceSemantic != nil {
		deps.PalaceSemantic = routeSemanticWriter{deps.PalaceSemantic}
	}
	if deps.PalaceIndex != nil {
		deps.PalaceIndex = routeIndexWriter{deps.PalaceIndex}
	}
	if deps.PalaceGraphMutation != nil {
		deps.PalaceGraphMutation = routeGraphWriter{deps.PalaceGraphMutation}
	}
	if deps.PalaceCrosslinkMutation != nil {
		deps.PalaceCrosslinkMutation = routeCrosslinkWriter{deps.PalaceCrosslinkMutation}
	}
	if deps.PalaceMaintenance != nil {
		deps.PalaceMaintenance = routeMaintenanceWriter{deps.PalaceMaintenance}
	}
	if deps.PalaceBackup != nil {
		deps.PalaceBackup = routeBackupWriter{deps.PalaceBackup}
	}
}

type routeStoreWriter struct{ seam.PalaceStore }

func (w routeStoreWriter) Set(ctx context.Context, database string, in seam.PalaceMemory) (seam.PalaceMemory, error) {
	return w.PalaceStore.Set(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), database, in)
}

type routeDatabaseCreator struct{ seam.PalaceDatabaseCreator }

func (w routeDatabaseCreator) CreateDatabase(ctx context.Context, in seam.PalaceDatabaseCreate) (seam.PalaceDatabaseCreateReceipt, error) {
	return w.PalaceDatabaseCreator.CreateDatabase(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

type routeMemoryWriter struct{ seam.PalaceMemoryService }

func (w routeMemoryWriter) MutateMemory(ctx context.Context, in seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	return w.PalaceMemoryService.MutateMemory(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

type routeSemanticWriter struct{ seam.PalaceSemanticService }

func (w routeSemanticWriter) EmbedMemory(ctx context.Context, in seam.PalaceEmbedRequest) (seam.PalaceEmbedReceipt, error) {
	return w.PalaceSemanticService.EmbedMemory(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

type routeIndexWriter struct{ seam.PalaceIndexService }

func (w routeIndexWriter) StartIndex(ctx context.Context, in seam.PalaceIndexStart) (seam.PalaceIndexRun, error) {
	return w.PalaceIndexService.StartIndex(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

func (w routeIndexWriter) ControlIndex(ctx context.Context, in seam.PalaceIndexControl) (seam.PalaceIndexRun, error) {
	return w.PalaceIndexService.ControlIndex(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

type routeGraphWriter struct {
	seam.PalaceGraphMutationService
}

func (w routeGraphWriter) MutateGraph(ctx context.Context, in seam.PalaceGraphMutation) (seam.PalaceGraphReceipt, error) {
	return w.PalaceGraphMutationService.MutateGraph(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

type routeCrosslinkWriter struct {
	seam.PalaceCrosslinkMutationService
}

func (w routeCrosslinkWriter) MutateCrosslink(ctx context.Context, in seam.PalaceCrosslinkMutation) (seam.PalaceCrosslinkReceipt, error) {
	return w.PalaceCrosslinkMutationService.MutateCrosslink(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

type routeMaintenanceWriter struct{ seam.PalaceMaintenanceService }

func (w routeMaintenanceWriter) RepairPalace(ctx context.Context, in seam.PalaceMaintenanceRepairRequest) (seam.PalaceMaintenanceRepairReceipt, error) {
	return w.PalaceMaintenanceService.RepairPalace(routeWriterContext(ctx, seam.WriterKindMaintenanceRepair), in)
}

type routeBackupWriter struct{ seam.PalaceBackupService }

func (w routeBackupWriter) Backup(ctx context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return w.PalaceBackupService.Backup(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

func (w routeBackupWriter) Restore(ctx context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return w.PalaceBackupService.Restore(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}

func (w routeBackupWriter) Rehearse(ctx context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return w.PalaceBackupService.Rehearse(routeWriterContext(ctx, seam.WriterKindMemoryBankGUI), in)
}
