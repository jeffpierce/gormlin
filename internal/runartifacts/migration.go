package runartifacts

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration is returned to host composition, which owns registration and the
// ordered migration list. Version 100 is reserved for this catalog.
func Migration() ledger.Migration {
	return ledger.Migration{Version: 100, Name: "jobs-run-artifacts", SQL: []string{
		`CREATE TABLE run_artifact_publications (
			publication_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL,
			run_id TEXT NOT NULL,
			task_id TEXT NOT NULL DEFAULT '',
			attempt_id TEXT NOT NULL DEFAULT '',
			work_origin_id TEXT NOT NULL DEFAULT '',
			operation_id TEXT NOT NULL,
			tool_call_id TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			intent TEXT NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE(operation_id,tool_call_id)
		)`,
		`CREATE INDEX run_artifact_publications_run ON run_artifact_publications(principal_id,run_id,created_at,publication_id)`,
		`CREATE TABLE run_artifact_file_versions (
			version_id TEXT PRIMARY KEY,
			publication_id TEXT NOT NULL REFERENCES run_artifact_publications(publication_id),
			ordinal INTEGER NOT NULL,
			location_id TEXT NOT NULL,
			location_intent TEXT NOT NULL,
			repository TEXT NOT NULL DEFAULT '',
			path TEXT NOT NULL,
			commit_id TEXT NOT NULL DEFAULT '',
			commit_scope_json TEXT NOT NULL DEFAULT '',
			mode TEXT NOT NULL DEFAULT '',
			file_exists INTEGER NOT NULL CHECK(file_exists IN(0,1)),
			object_digest TEXT NOT NULL DEFAULT '',
			object_media_type TEXT NOT NULL DEFAULT '',
			object_size INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			UNIQUE(publication_id,ordinal)
		)`,
		`CREATE INDEX run_artifact_file_location ON run_artifact_file_versions(location_id,path,created_at,version_id)`,
		`CREATE TABLE run_artifact_resource_refs (
			publication_id TEXT NOT NULL REFERENCES run_artifact_publications(publication_id),
			ordinal INTEGER NOT NULL,
			kind TEXT NOT NULL,
			resource_id TEXT NOT NULL,
			attempt_id TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			PRIMARY KEY(publication_id,ordinal)
		)`,
		`CREATE TABLE run_artifact_catalog_snapshots (
			snapshot_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL,
			run_id TEXT NOT NULL,
			catalog_revision INTEGER NOT NULL,
			observed_at TEXT NOT NULL,
			state TEXT NOT NULL,
			file_count INTEGER NULL,
			uncommitted_count INTEGER NULL,
			resource_count INTEGER NULL,
			source_set_id TEXT NOT NULL DEFAULT '',
			source_set_digest TEXT NOT NULL DEFAULT '',
			source_set_state TEXT NOT NULL DEFAULT 'unavailable',
			issues_json TEXT NOT NULL,
			UNIQUE(principal_id,run_id,snapshot_id)
		)`,
		`CREATE INDEX run_artifact_catalog_run ON run_artifact_catalog_snapshots(principal_id,run_id,catalog_revision DESC)`,
		`CREATE TABLE run_artifact_catalog_files (
			snapshot_id TEXT NOT NULL REFERENCES run_artifact_catalog_snapshots(snapshot_id) ON DELETE CASCADE,
			ordinal INTEGER NOT NULL,
			artifact_id TEXT NOT NULL,
			entry_json TEXT NOT NULL,
			PRIMARY KEY(snapshot_id,ordinal),
			UNIQUE(snapshot_id,artifact_id)
		)`,
		`CREATE TABLE run_artifact_catalog_resources (
			snapshot_id TEXT NOT NULL REFERENCES run_artifact_catalog_snapshots(snapshot_id) ON DELETE CASCADE,
			ordinal INTEGER NOT NULL,
			resource_id TEXT NOT NULL,
			entry_json TEXT NOT NULL,
			PRIMARY KEY(snapshot_id,ordinal),
			UNIQUE(snapshot_id,resource_id)
		)`,
		`CREATE INDEX run_artifact_catalog_source_set ON run_artifact_catalog_files(snapshot_id,ordinal)`,
		`CREATE TABLE run_artifact_catalog_open_receipts (
			snapshot_id TEXT NOT NULL REFERENCES run_artifact_catalog_snapshots(snapshot_id) ON DELETE CASCADE,
			ordinal INTEGER NOT NULL,
			command_id TEXT NOT NULL,
			receipt_json TEXT NOT NULL,
			PRIMARY KEY(snapshot_id,ordinal),
			UNIQUE(snapshot_id,command_id)
		)`,
		`CREATE TABLE run_artifact_evidence_exports (
			export_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL,
			run_id TEXT NOT NULL,
			resource_kind TEXT NOT NULL,
			resource_id TEXT NOT NULL,
			attempt_id TEXT NOT NULL DEFAULT '',
			artifact_id TEXT NOT NULL,
			source_id TEXT NOT NULL,
			path TEXT NOT NULL,
			object_digest TEXT NOT NULL,
			object_media_type TEXT NOT NULL,
			object_size INTEGER NOT NULL,
			coverage_json TEXT NOT NULL,
			exit_observed INTEGER NOT NULL CHECK(exit_observed IN(0,1)),
			exit_code INTEGER NULL,
			created_at TEXT NOT NULL,
			UNIQUE(principal_id,run_id,resource_kind,resource_id,attempt_id,object_digest)
		)`,
		`CREATE TABLE run_artifact_open_commands (
			principal_id TEXT NOT NULL,
			command_id TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			run_id TEXT NOT NULL,
			snapshot_id TEXT NOT NULL,
			artifact_id TEXT NOT NULL,
			source_id TEXT NOT NULL,
			editor_config_revision INTEGER NOT NULL DEFAULT 0,
			editor_config_json TEXT NOT NULL DEFAULT '{}',
			state TEXT NOT NULL,
			receipt_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(principal_id,command_id)
		)`,
		`CREATE INDEX run_artifact_open_run ON run_artifact_open_commands(principal_id,run_id,created_at,command_id)`,
	}}
}
