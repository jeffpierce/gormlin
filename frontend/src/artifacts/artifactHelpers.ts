import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { UISurface } from '../bridge/uiEventClient';
import { reportRenderFailure, reportRenderOk } from './artifactFailureGate';
import type { OutageStage } from './artifactFailureGate';
import type { ArtifactReceipt } from './artifactTypes';

/** Where an artifact is drawn: the chat's inline card, the Artifacts stage tab, or the Board's review slot. */
export type ArtifactSurfaceKind = 'chat' | 'artifacts_tab' | 'board_slot';
const UI_SURFACE: Readonly<Record<ArtifactSurfaceKind, UISurface>> = { chat: 'chat', artifacts_tab: 'shell', board_slot: 'board' };

function identity(receipt: ArtifactReceipt): Record<string, string | number> {
  return { id: receipt.id, version: receipt.version, digest: receipt.digest, family: receipt.family, size: receipt.size };
}

/** A preview that could not be drawn, logged per cause as one outage (artifactFailureGate). The caller keeps Download on offer.
 * `stage` is what failed: the host's preview answer (`preview`) or drawing what the host sent (`draw`, the default). */
export function artifactFailure(receipt: ArtifactReceipt, cause: unknown, surface: ArtifactSurfaceKind = 'chat', stage: OutageStage = 'draw'): string {
  const code = cause instanceof Error ? cause.message || cause.name || 'render_error' : typeof cause === 'string' ? cause : 'render_error';
  // An error that carries a `detail` (the mermaid script failing to load) keeps the underlying reason in the line.
  const reason = cause instanceof Error ? (cause as { detail?: unknown }).detail : undefined;
  reportRenderFailure(code, UI_SURFACE[surface], { ...identity(receipt), surface, ...(typeof reason === 'string' ? { detail: reason.slice(0, 200) } : {}) }, stage);
  return 'This preview could not be shown. You can still download the file.';
}

/** The host answered a preview request: ends the open preview-request outages, and nothing else (an image that failed to load stays failed). */
export function artifactPreviewArrived(): void { reportRenderOk({ stage: 'preview' }); }
/** An image or media element loaded: ends the open outage of that load cause (e.g. `image_load_failed`), and nothing else. */
export function artifactLoaded(cause: string): void { reportRenderOk({ stage: 'draw', cause }); }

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

/**
 * The artifact's page named text or border colors that read below 4.5:1 on the app's surface, and its frame lifted them
 * (artifactFrameScript): debug, with how many colors changed out of how many elements were checked.
 */
export function artifactContrastLifted(receipt: ArtifactReceipt, surface: ArtifactSurfaceKind, changed: number, checked: number): void {
  reportActiveUIEvent({ level: 'debug', event: 'artifact.contrast_lifted', surface: UI_SURFACE[surface], cause: 'below_4_5_on_app_surface',
    fields: { ...identity(receipt), surface, changed, checked } });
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

/** Who made an artifact, in which run (operation) and when, and its content hash: what lets the operator tell two similar artifacts apart. */
export function artifactProvenance(receipt: ArtifactReceipt): string {
  const when = Date.parse(receipt.created_at);
  const parts = [
    receipt.author_agent ? `by ${receipt.author_agent.replace(/^agent:/, '')}` : '',
    // A record from before artifacts kept their time carries the host's 1970-01-01 sentinel: that is "not known", so no
    // date is shown rather than 12/31/1969.
    Number.isFinite(when) && when > 0 ? new Date(when).toLocaleString() : '',
    receipt.operation_id ? `run ${receipt.operation_id.slice(0, 8)}` : '',
    receipt.digest ? `sha256 ${receipt.digest.slice(0, 8)}` : '',
  ];
  return parts.filter((part) => part !== '').join(' · ');
}

export function formatArtifactSize(size: number): string {
  if (size < 1024) return `${size} B`;
  const units = ['KB', 'MB', 'GB', 'TB']; let value = size / 1024; let index = 0;
  while (value >= 1024 && index < units.length - 1) { value /= 1024; index += 1; }
  return `${value.toFixed(value >= 10 ? 0 : 1)} ${units[index]}`;
}
