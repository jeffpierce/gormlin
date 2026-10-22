import { useCallback, useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { Schema } from '../bridge/schemaNames';

/** One key of gormlin.json that was not applied, with the host's reason. */
export interface ConfigFileIssue { readonly key: string; readonly cause: string; readonly detail: string }

/** gormlin.config.file.status.v1: the outcome of the latest watched gormlin.json occurrence. */
export interface ConfigFileStatus {
  readonly sequence: number;
  readonly path: string;
  readonly observed_at: string;
  readonly file_digest?: string;
  readonly outcome: string;
  readonly revision?: number;
  readonly command_id?: string;
  readonly applied_keys: readonly string[];
  readonly skipped: readonly ConfigFileIssue[];
  readonly message: string;
}

function isRecord(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null && !Array.isArray(value); }

export function parseConfigFileStatus(value: unknown): ConfigFileStatus | null {
  if (!isRecord(value) || typeof value.outcome !== 'string' || typeof value.message !== 'string' || typeof value.sequence !== 'number') return null;
  const skipped = Array.isArray(value.skipped) ? value.skipped.filter(isRecord).map((row) => ({
    key: typeof row.key === 'string' ? row.key : '', cause: typeof row.cause === 'string' ? row.cause : '',
    detail: typeof row.detail === 'string' ? row.detail : '' })) : [];
  return {
    sequence: value.sequence, path: typeof value.path === 'string' ? value.path : '',
    observed_at: typeof value.observed_at === 'string' ? value.observed_at : '',
    ...(typeof value.file_digest === 'string' ? { file_digest: value.file_digest } : {}),
    outcome: value.outcome, ...(typeof value.revision === 'number' ? { revision: value.revision } : {}),
    ...(typeof value.command_id === 'string' ? { command_id: value.command_id } : {}),
    applied_keys: Array.isArray(value.applied_keys) ? value.applied_keys.filter((key): key is string => typeof key === 'string') : [],
    skipped, message: value.message,
  };
}

/** Outcomes that stay until dismissed: something in the file did not land. */
const PERSISTENT = new Set(['partially_applied', 'not_applied', 'rejected', 'unreadable', 'waiting']);
/** A clean apply is confirmed briefly, and only when it just happened. */
const CONFIRM_MS = 8000;
const FRESH_MS = 60_000;
const DISMISSED_KEY = 'gormlin.configFile.dismissed';

function noticeKey(status: ConfigFileStatus): string { return `${status.outcome}|${status.file_digest ?? ''}|${status.message}`; }

function readDismissed(): string | null {
  try { return localStorage.getItem(DISMISSED_KEY); } catch { return null; }
}

export function configFileNoticeVisible(status: ConfigFileStatus, dismissed: string | null, now: number): boolean {
  if (dismissed === noticeKey(status)) return false;
  if (PERSISTENT.has(status.outcome)) return true;
  if (status.outcome === 'current') return status.skipped.length > 0;
  if (status.outcome === 'applied') return now - Date.parse(status.observed_at) < FRESH_MS;
  return false;
}

/** Follows the host's gormlin.json outcomes and decides what the shell shows. */
export function useConfigFileNotice(client: HostClient) {
  const [status, setStatus] = useState<ConfigFileStatus | null>(null);
  const [dismissed, setDismissed] = useState<string | null>(readDismissed);
  const [, setTick] = useState(0);
  useEffect(() => client.subscribeEvents((event) => {
    if (event.schema_version !== Schema.ConfigFileStatus) return;
    const parsed = parseConfigFileStatus(event.payload);
    if (parsed) setStatus((current) => current && current.sequence > parsed.sequence && current.observed_at >= parsed.observed_at ? current : parsed);
  }), [client]);
  useEffect(() => {
    if (!status || status.outcome !== 'applied') return undefined;
    const timer = setTimeout(() => setTick((value) => value + 1), CONFIRM_MS);
    return () => clearTimeout(timer);
  }, [status]);
  const dismiss = useCallback(() => {
    if (!status) return;
    const key = noticeKey(status);
    setDismissed(key);
    try { localStorage.setItem(DISMISSED_KEY, key); } catch { /* storage can be disabled; the dismissal lasts this session */ }
  }, [status]);
  const confirmedLongAgo = status?.outcome === 'applied' && Date.now() - Date.parse(status.observed_at) >= CONFIRM_MS;
  const visible = status !== null && !confirmedLongAgo && configFileNoticeVisible(status, dismissed, Date.now());
  return { notice: visible ? status : null, dismiss };
}
