package seam

import (
	"context"
	"time"
)

const DAGLogExportSchema = "gormlin.dag.log.export.v1"
const DAGLogExportedSchema = "gormlin.dag.log.exported.v1"

type DAGLogExportCommand struct {
	Endpoint            SurfaceEndpoint `json:"-"`
	CommandID           OpaqueID        `json:"command_id"`
	RunID               OpaqueID        `json:"run_id"`
	ExpectedRunRevision int64           `json:"expected_run_revision"`
}

type DAGLogExportReceipt struct {
	SchemaVersion string    `json:"schema_version"`
	CommandID     OpaqueID  `json:"command_id"`
	ReceiptID     OpaqueID  `json:"receipt_id"`
	PrincipalID   OpaqueID  `json:"principal_id"`
	RunID         OpaqueID  `json:"run_id"`
	RunRevision   int64     `json:"run_revision"`
	CreatedAt     time.Time `json:"created_at"`
	FirstSequence int64     `json:"first_sequence"`
	LastSequence  int64     `json:"last_sequence"`
	EntryCount    int       `json:"entry_count"`
	PrunedThrough int64     `json:"pruned_through"`
	Digest        string    `json:"digest"`
	Size          int64     `json:"size"`
	MediaType     string    `json:"media_type"`
	URI           string    `json:"uri"`
	Path          string    `json:"path"`
	Replayed      bool      `json:"replayed"`
}

type DAGLogExporter interface {
	ExportDAGLog(context.Context, DAGLogExportCommand) (DAGLogExportReceipt, error)
}
