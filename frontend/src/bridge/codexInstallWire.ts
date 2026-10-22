import { Schema } from './schemaNames';

export type CodexInstallState = 'idle' | 'starting' | 'running' | 'cancelling' | 'done' | 'failed' | 'cancelled' | 'already_present';
/** Value-only mirror of internal/seam/codex_install.go. */
export interface CodexInstallObservation {
  readonly schema_version: typeof Schema.CodexInstall;
  readonly command_id?: string;
  readonly state: CodexInstallState;
  readonly started_at?: string;
  readonly observed_at: string;
  readonly exit_code?: number;
  readonly duration_ms?: number;
  readonly termination_error?: string;
  readonly process_error?: string;
  readonly cause_type?: string;
  readonly codex_found?: boolean;
  readonly codex_path?: string;
  readonly discovery_cause?: string;
}
export interface CodexInstallClient {
  readCodexInstall(): Promise<CodexInstallObservation>;
  installCodex(): Promise<CodexInstallObservation>;
  cancelCodexInstall(commandID: string): Promise<CodexInstallObservation>;
}
export const codexInstallActive = (state: CodexInstallState): boolean => ['starting', 'running', 'cancelling'].includes(state);
