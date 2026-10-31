import type { PalaceFaceState } from './requestPolicyWire';

export type DiagnosticSectionName = 'session' | 'build' | 'metrics' | 'components' | 'host_tasks' | 'tool_faces' | 'storage' | 'config_file';
export interface HostDiagnosticsRequest {
  readonly sections?: readonly DiagnosticSectionName[];
  readonly after_seq?: number;
  readonly limit?: number;
  readonly count_errors_after_seq?: number;
}
export interface DiagnosticEntry {
  readonly seq?: number;
  readonly time: string;
  readonly level: string;
  readonly module: string;
  readonly message: string;
  readonly operation_id?: string;
  readonly trace_id?: string;
  readonly error_type?: string;
  readonly cause?: string;
  readonly attrs: Readonly<Record<string, string>>;
  readonly previous_session: boolean;
}
export interface HostDiagnosticsRecent {
  readonly entries: readonly DiagnosticEntry[];
  readonly newest_seq: number;
  readonly newest_error_seq: number;
  readonly errors_after: number;
  /** Current-session WARN rows after the same cursor as errors_after. */
  readonly warnings_after: number;
  readonly rolled_off: number;
  readonly capacity: number;
  readonly log_path: string;
  readonly logging: { readonly desired_format: string; readonly desired_path: string; readonly desired_retention_budget_bytes: number; readonly observed_format: string; readonly observed_path: string; readonly observed_retention_budget_bytes: number; readonly retained_compressed_bytes: number; readonly retention_keeping_seconds: number; readonly retention_error?: string; readonly runtime_error?: string; readonly consumer_error?: string; readonly configuration_revision: number };
}
export interface DiagnosticSectionError {
  readonly code: string;
  readonly message: string;
  readonly underlying_cause?: { readonly source: string; readonly type: string; readonly message: string };
}
export interface HostDiagnosticsReply {
  readonly captured_at: string;
  readonly session_id: string;
  readonly recent: HostDiagnosticsRecent;
  readonly session?: Readonly<Record<string, unknown>>;
  readonly build?: Readonly<Record<string, unknown>>;
  readonly metrics?: Readonly<Record<string, unknown>>;
  readonly components?: Readonly<Record<string, unknown>>;
  readonly host_tasks?: Readonly<Record<string, unknown>>;
  readonly tool_faces?: { readonly composed: boolean; readonly faces: readonly PalaceFaceState[] } | DiagnosticSectionError;
  /** The data root, each home's path and state on disk, and the in-process journal frame count. */
  readonly storage?: Readonly<Record<string, unknown>>;
  /** Outcome of the latest watched gormlin.json edit. */
  readonly config_file?: Readonly<Record<string, unknown>>;
}
