import type { HostClient } from '../bridge/client';
import type { LocalModelSnapshot, LocalModelSetupState } from '../bridge/generated/onboardingLocal.gen';
import type { UIEventInput } from '../bridge/uiEventClient';
import { subscribeStateTopic } from '../bridge/stateTopic';
import { setupCause } from './setupDiagnostics';

type Client = Pick<HostClient, 'readOllamaEmbeddingSetup' | 'startOllamaEmbeddingSetup' | 'cancelOnboardingLocalModel' | 'subscribeEvents' | 'uiEvent'>;
export interface OllamaSetupView { readonly reply?: LocalModelSnapshot; readonly reading: boolean; readonly error: string; readonly version: number }
export const ollamaSetupReady = (state: LocalModelSetupState | undefined): boolean => state?.daemon_state === 'reachable' && state.embedding_state === 'present' && Boolean(state.digest);
export const ollamaSetupRunning = (reply?: LocalModelSnapshot): boolean => reply?.operation?.kind === 'embedding_setup' && ['queued', 'running'].includes(reply.operation.status);
export function ollamaSetupAction(state: LocalModelSetupState | undefined): 'install' | 'pull' | 'start' | undefined {
  if (!state || ollamaSetupReady(state)) return undefined;
  if (state.install_state === 'missing' && state.install_available && state.endpoint_scope === 'local') return 'install';
  if (state.daemon_state === 'reachable' && state.embedding_state === 'missing') return 'pull';
  if (state.install_state === 'installed' && state.daemon_state === 'unreachable' && state.endpoint_scope === 'local') return 'start';
  return undefined;
}
export function ollamaSetupContinueLabel(action: ReturnType<typeof ollamaSetupAction>): 'Decline and continue' | 'Continue' {
  return action ? 'Decline and continue' : 'Continue';
}
/** Host operation ownership survives panel changes; the renderer only observes. */
export class OllamaSetupOwner {
  private reply?: LocalModelSnapshot;
  private operationID?: string;
  private busy = false;
  private refresh = false;
  private error = '';
  private version = 0;
  private epoch = 0;
  private stopPush?: () => void;
  private stopWindow?: () => void;
  private listeners = new Set<(state: OllamaSetupView) => void>();
  constructor(private readonly client: Client, private readonly report: (event: UIEventInput) => void, private readonly mint = () => crypto.randomUUID()) {}
  snapshot(): OllamaSetupView { return { reply: this.reply, reading: this.busy, error: this.error, version: this.version }; }
  subscribe(listener: (state: OllamaSetupView) => void): () => void {
    this.listeners.add(listener); listener(this.snapshot());
    // The host reports each change of a local model operation as one event; the setup is read when one arrives.
    this.stopPush ??= subscribeStateTopic(this.client, 'onboarding.local', () => this.read());
    // Ollama or its daemon can change outside Gormlin and the host has no event for that. There is no probe loop: the
    // setup is read when the window regains focus or becomes visible, and on the operator's Check again.
    if (!this.stopWindow && typeof window !== 'undefined') {
      const again = () => { if (document.visibilityState !== 'hidden') this.read(); };
      window.addEventListener('focus', again); document.addEventListener('visibilitychange', again);
      this.stopWindow = () => { window.removeEventListener('focus', again); document.removeEventListener('visibilitychange', again); };
    }
    this.read();
    return () => { this.listeners.delete(listener); if (!this.listeners.size) { this.epoch += 1; this.stopPush?.(); this.stopPush = undefined; this.stopWindow?.(); this.stopWindow = undefined; } };
  }
  private publish(): void { const state = this.snapshot(); this.listeners.forEach((fn) => fn(state)); }
  read(): void { this.refresh = true; void this.observe(); }
  private received(reply: LocalModelSnapshot): void {
    if (reply.operation_error === 'operation_not_found') { this.operationID = undefined; this.refresh = true; }
    this.reply = reply; this.error = ''; this.version += 1;
    if (reply.operation?.kind === 'embedding_setup') this.operationID = reply.operation.operation_id;
    const state = reply.setup_state;
    this.report({ level: reply.operation?.status === 'failed' ? 'warn' : 'info', event: 'ollama.setup_observed', surface: 'shell',
      operation_id: reply.operation?.operation_id, cause: reply.operation_error ? setupCause({ code: reply.operation_error }) : (reply.operation?.cause || state?.cause) ? setupCause({ code: reply.operation?.cause || state?.cause }) : undefined,
      fields: { revision: reply.config_revision, install: state?.install_state ?? 'absent', daemon: state?.daemon_state ?? 'absent', embedding: state?.embedding_state ?? 'absent', stage: reply.operation?.stage ?? '', status: reply.operation?.status ?? '' } });
    this.publish();
  }
  private failed(value: unknown): void {
    const cause = setupCause(value); this.error = `Ollama setup could not be confirmed (${cause}). Check again to read it.`;
    this.report({ level: 'warn', event: 'ollama.setup_observation_failed', surface: 'shell', cause, operation_id: this.operationID });
    this.publish();
  }
  private async observe(): Promise<void> {
    if (!this.listeners.size || this.busy) return;
    const epoch = this.epoch; this.busy = true; this.refresh = false; this.publish();
    try {
      const reply = await this.client.readOllamaEmbeddingSetup(this.operationID);
      if (this.listeners.size && epoch === this.epoch) this.received(reply);
    } catch (cause) {
      if (this.listeners.size && epoch === this.epoch) {
        if (setupCause(cause) === 'operation_not_found') { this.operationID = undefined; this.refresh = true; }
        this.failed(cause);
      }
    } finally { this.busy = false; this.publish(); if (this.listeners.size && (this.refresh || epoch !== this.epoch)) void this.observe(); }
  }
  async start(): Promise<void> {
    if (!this.listeners.size || this.busy || ollamaSetupRunning(this.reply) || !ollamaSetupAction(this.reply?.setup_state)) return;
    this.operationID = this.mint(); const epoch = this.epoch; this.busy = true; this.publish();
    try { const reply = await this.client.startOllamaEmbeddingSetup(this.operationID); if (this.listeners.size && epoch === this.epoch) this.received(reply); }
    catch (cause) { if (this.listeners.size && epoch === this.epoch) this.failed(cause); }
    finally { this.busy = false; this.publish(); if (this.listeners.size && (this.refresh || epoch !== this.epoch)) void this.observe(); }
    // A lost acknowledgement is observed by the exact caller command ID;
    // installer commands are never automatically repeated.
  }
  async cancel(): Promise<void> {
    const id = this.reply?.operation?.operation_id;
    if (!this.listeners.size || this.busy || !id || !ollamaSetupRunning(this.reply)) return;
    const epoch = this.epoch; this.busy = true; this.publish();
    try { const reply = await this.client.cancelOnboardingLocalModel(id, this.mint()); if (this.listeners.size && epoch === this.epoch) this.received(reply); }
    catch (cause) { if (this.listeners.size && epoch === this.epoch) this.failed(cause); }
    finally { this.busy = false; this.publish(); if (this.listeners.size && (this.refresh || epoch !== this.epoch)) void this.observe(); }
  }
}
