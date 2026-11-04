// Package palacebackup is the palace_backup agent tool. A backup is a copy of the
// Palace data directory (storage-four-homes-2026-10-27.md), so the tool has one
// action, `backup`, and one call shape: {"action":"backup"}. There is no
// manifest, digest, verify, rehearse, list or restore verb; restoring is copying
// the directory back while Gormlin is stopped.
package palacebackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_backup"

// maxArguments bounds the request before any decode.
const maxArguments = 4 << 10

// backupBudget keeps a wedged copy from holding a tool call open forever; it is
// not a performance expectation.
const backupBudget = 30 * time.Minute

const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["backup"]}}}`

type Error struct {
	Code    seam.Code
	Message string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: FamilyName,
		Description: "Back up the Palace: copies the whole Palace data directory (every database, its journal and the catalog) into a new backups/<timestamp>/ folder beside the live files, while no Palace write is in flight. " +
			"Takes only {\"action\":\"backup\"} and returns the folder path, file count and byte count. To restore, stop Gormlin and copy the folder's files back over the Palace directory.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. service may be nil, and the tool then refuses with
// ERR-ROUTE-UNAVAILABLE: "this host cannot back up" must not read as "backed up".
func Register(registry *tools.Registry, service seam.PalaceBackupService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceBackupService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if err := decodeBackup(call.Arguments); err != nil {
			return tools.ToolResult{}, err
		}
		if service == nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable, Message: "Palace backup is unavailable on this host"}
		}
		ctx, cancel := context.WithTimeout(ctx, backupBudget)
		defer cancel()
		if err := authorize(ctx, service); err != nil {
			return tools.ToolResult{}, err
		}
		result, err := service.Backup(ctx)
		if err != nil {
			code, level := seam.CodeRouteUnavailable, slog.LevelWarn
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				code, level = seam.CodeCancelled, slog.LevelInfo
			}
			slog.Log(ctx, level, "Palace backup failed", "module", "tools", "family", FamilyName, "receipt", true,
				"effect", "the agent got an error and no backup was made", "error", err)
			return tools.ToolResult{}, &Error{Code: code, Message: "Palace backup failed: " + err.Error(), Cause: err}
		}
		return tools.JSONResult(result)
	}
}

func decodeBackup(raw []byte) error {
	if len(raw) > maxArguments {
		return &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace backup arguments exceed the request bound"}
	}
	var p struct {
		Action string `json:"action"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil || p.Action != "backup" {
		return &Error{Code: seam.CodeProtocolUnqualified, Message: `palace_backup takes only {"action":"backup"}`}
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return &Error{Code: seam.CodeProtocolUnqualified, Message: "trailing Palace backup arguments"}
	}
	return nil
}

// authorize asks the face gate (if any) for write access to every database the
// copy contains. A refusal is returned exactly as the gate worded it.
func authorize(ctx context.Context, service seam.PalaceBackupService) error {
	if seam.PalaceGateFrom(ctx) == nil {
		return nil
	}
	databases, err := service.BackupDatabases(ctx)
	if err != nil {
		return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace backup could not list the databases it would copy: " + err.Error(), Cause: err}
	}
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: "backup", Class: seam.PalaceAccessClassWrite, Databases: databases}
	slog.DebugContext(ctx, "Palace access request", "module", "tools", "family", req.Family, "action", req.Action, "databases", req.Databases)
	if err := seam.AuthorizePalace(ctx, req); err != nil {
		slog.DebugContext(ctx, "Palace access refused", "module", "tools", "family", req.Family, "action", req.Action, "error", err)
		return err
	}
	return nil
}
