// How long a sent message waits in the composer's hold, where Esc still cancels it and restores the text and
// attachments. The one place these durations live. BUSY mirrors the host default (seam.DefaultComposerSendHoldMS)
// and is what config.composer.send_hold_ms overrides; IDLE is the shorter hold for a conversation with no turn running.
export const BUSY_SEND_HOLD_MS = 1500;
export const IDLE_SEND_HOLD_MS = 600;

export type SendHoldKind = 'interrupt' | 'busy' | 'idle';

/** The hold for one send. An interrupt/steer send is never held (it must act now). A configured 0 turns every hold
 * off; a configured value below the idle default also caps the idle hold, so the setting never lengthens a send. */
export function sendHoldFor(busy: boolean, interrupt: boolean, configuredBusyMS: number): { readonly kind: SendHoldKind; readonly ms: number } {
  if (interrupt) return { kind: 'interrupt', ms: 0 };
  if (busy) return { kind: 'busy', ms: Math.max(0, configuredBusyMS) };
  return { kind: 'idle', ms: Math.max(0, Math.min(IDLE_SEND_HOLD_MS, configuredBusyMS)) };
}
