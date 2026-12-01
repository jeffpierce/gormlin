import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { ArtifactReceipt } from './artifactTypes';

export function artifactFailure(receipt: ArtifactReceipt, cause: unknown): string {
  const code = cause instanceof Error ? cause.message || cause.name || 'render_error' : typeof cause === 'string' ? cause : 'render_error';
  reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: 'chat', cause: code,
    fields: { digest: receipt.digest, family: receipt.family, size: receipt.size } });
  return 'This preview could not be shown. You can still download the file.';
}
export function formatArtifactSize(size: number): string {
  if (size < 1024) return `${size} B`;
  const units = ['KB', 'MB', 'GB', 'TB']; let value = size / 1024; let index = 0;
  while (value >= 1024 && index < units.length - 1) { value /= 1024; index += 1; }
  return `${value.toFixed(value >= 10 ? 0 : 1)} ${units[index]}`;
}
