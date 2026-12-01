import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { UISurface } from '../bridge/uiEventClient';
import type { ArtifactReceipt } from './artifactTypes';

/** Where an artifact is drawn: the chat's inline card, the Artifacts stage tab, or the Board's review slot. */
export type ArtifactSurfaceKind = 'chat' | 'artifacts_tab' | 'board_slot';
const UI_SURFACE: Readonly<Record<ArtifactSurfaceKind, UISurface>> = { chat: 'chat', artifacts_tab: 'shell', board_slot: 'board' };

function identity(receipt: ArtifactReceipt): Record<string, string | number> {
  return { id: receipt.id, version: receipt.version, digest: receipt.digest, family: receipt.family, size: receipt.size };
}

/** A preview that could not be drawn: warned with its cause. The caller keeps Download on offer. */
export function artifactFailure(receipt: ArtifactReceipt, cause: unknown, surface: ArtifactSurfaceKind = 'chat'): string {
  const code = cause instanceof Error ? cause.message || cause.name || 'render_error' : typeof cause === 'string' ? cause : 'render_error';
  reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: UI_SURFACE[surface], cause: code,
    fields: { ...identity(receipt), surface } });
  return 'This preview could not be shown. You can still download the file.';
}

const shown = new Set<string>();
/** An artifact is on screen (debug). One line per artifact version, place and form, not one per redraw. */
export function artifactShown(receipt: ArtifactReceipt, surface: ArtifactSurfaceKind, form: string): void {
  const key = `${receipt.digest}:${receipt.version}:${surface}:${form}`;
  if (shown.has(key)) return;
  if (shown.size > 500) shown.clear();
  shown.add(key);
  reportActiveUIEvent({ level: 'debug', event: 'artifact.shown', surface: UI_SURFACE[surface],
    fields: { ...identity(receipt), surface, form } });
}

/** The operator, or an auto-open for a text artifact, put an artifact in front of the operator (info receipt). */
export function artifactOpened(receipt: ArtifactReceipt, surface: ArtifactSurfaceKind, cause: string): void {
  reportActiveUIEvent({ level: 'info', event: 'artifact.opened', surface: UI_SURFACE[surface], cause,
    ...(receipt.conversation ? { conversation_id: receipt.conversation } : {}), fields: { ...identity(receipt), surface } });
}

/** Why an artifact did or did not open by itself (debug). */
export function artifactAutoOpenDecision(receipt: ArtifactReceipt, decision: string): void {
  reportActiveUIEvent({ level: 'debug', event: 'artifact.auto_open', surface: 'shell', cause: decision,
    fields: { ...identity(receipt), decision } });
}

export function formatArtifactSize(size: number): string {
  if (size < 1024) return `${size} B`;
  const units = ['KB', 'MB', 'GB', 'TB']; let value = size / 1024; let index = 0;
  while (value >= 1024 && index < units.length - 1) { value /= 1024; index += 1; }
  return `${value.toFixed(value >= 10 ? 0 : 1)} ${units[index]}`;
}
