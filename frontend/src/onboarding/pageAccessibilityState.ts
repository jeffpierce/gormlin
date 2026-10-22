import type { ConfigApplyReceipt, PageAccessibilityPolicy, RequestPolicyClient } from '../bridge/requestPolicyWire';
import type { UIEventInput } from '../bridge/uiEventWire';
import { setupCause } from './setupDiagnostics';

type Choice = Exclude<PageAccessibilityPolicy, ''>;
interface Pending { choice: Choice; command: string; revision?: number; baseline?: PageAccessibilityPolicy; rejected?: boolean }
export interface PageAccessibilityState { readonly loaded: boolean; readonly version: number; readonly preference?: PageAccessibilityPolicy; readonly revision?: number; readonly persisting: boolean; readonly error: string }
/** Shares the actual config authority, with retry ownership outside the wizard. */
export class PageAccessibilityOwner {
  private version = 0;
  private current?: { revision: number; preference: PageAccessibilityPolicy };
  private pending?: Pending;
  private queued?: Choice;
  private alive = false;
  private ready = false;
  private epoch = 0;
  private working = false;
  private refresh = false;
  private error = '';
  private delay = 250;
  private timer?: ReturnType<typeof setTimeout>;
  private listener?: (state: PageAccessibilityState) => void;
  constructor(private readonly client: Pick<RequestPolicyClient, 'readConfig' | 'applyConfig'>, private readonly report: (event: UIEventInput) => void, private readonly mint = () => crypto.randomUUID()) {}
  snapshot(): PageAccessibilityState { return { loaded: Boolean(this.current), version: this.version, preference: this.current?.preference, revision: this.current?.revision, persisting: Boolean(this.pending), error: this.error }; }
  start(listener: (state: PageAccessibilityState) => void): void { this.alive = true; this.epoch += 1; this.listener = listener; this.publish(); this.wake(); }
  stop(): void { this.alive = false; this.epoch += 1; this.listener = undefined; this.clear(); }
  setReady(ready: boolean): void { this.ready = ready; if (ready) this.wake(); }
  read(): void { this.refresh = true; this.wake(); }
  choose(choice: Choice): void {
    if (this.pending) this.queued = choice;
    else this.pending = { choice, command: this.mint(), revision: this.current?.revision, baseline: this.current?.preference };
    this.publish(); this.wake();
  }
  private publish(): void { if (this.alive) this.listener?.(this.snapshot()); }
  private clear(): void { if (this.timer !== undefined) clearTimeout(this.timer); this.timer = undefined; }
  private wake(): void { this.clear(); void this.run(); }
  private schedule(): void {
    if (!this.alive || !this.ready || this.timer !== undefined || this.current && !this.pending && !this.refresh) return;
    this.timer = setTimeout(() => { this.timer = undefined; void this.run(); }, this.delay);
  }
  private failed(stage: string, value: unknown): void {
    const cause = setupCause(value); this.error = `Accessibility preference could not be ${stage === 'read' ? 'read' : 'saved'} (${cause}). Retrying automatically.`;
    this.report({ level: 'warn', event: `onboarding.accessibility_${stage}_failed`, cause, surface: 'onboarding', operation_id: this.pending?.command,
      fields: { revision: this.pending?.revision ?? this.current?.revision ?? null, retry_ms: this.delay } });
    this.delay = Math.min(10_000, this.delay * 2); this.publish();
  }
  private valid(epoch: number): boolean { return this.alive && epoch === this.epoch; }
  private async run(): Promise<void> {
    if (!this.alive || !this.ready || this.working) return;
    this.working = true; const epoch = this.epoch; let stage = 'read';
    try {
      if (!this.current || this.refresh || this.pending && (this.pending.rejected || this.pending.revision === undefined)) {
        const view = await this.client.readConfig(); if (!this.valid(epoch)) return;
        this.current = { revision: view.revision, preference: view.general.page_accessibility_policy }; this.version += 1;
        this.refresh = false; this.delay = 250; if (!this.pending) this.error = ''; this.publish();
      }
      let pending = this.pending; if (!pending || !this.valid(epoch)) return;
      if (pending.rejected) {
        if (this.current!.preference !== pending.baseline) {
          this.report({ level: 'info', event: 'onboarding.accessibility_changed', surface: 'onboarding', operation_id: pending.command });
          this.pending = undefined; this.queued = undefined; this.error = ''; this.publish(); return;
        }
        pending = { choice: this.queued ?? pending.choice, command: this.mint(), revision: this.current!.revision, baseline: this.current!.preference };
        this.pending = pending; this.queued = undefined;
      }
      if (pending.revision === undefined) { pending.revision = this.current!.revision; pending.baseline = this.current!.preference; }
      stage = 'persist';
      const receipt = await this.client.applyConfig({ command_id: pending.command, expected_revision: pending.revision, patch: { general: { page_accessibility_policy: pending.choice } } });
      if (this.valid(epoch)) this.received(pending, receipt);
    } catch (cause) {
      if (this.valid(epoch)) { if (stage === 'persist' && setupCause(cause) === 'ERR-CONFIG-STALE' && this.pending) this.pending.rejected = true; this.failed(stage, cause); }
    } finally { this.working = false; this.schedule(); }
  }
  private received(pending: Pending, receipt: ConfigApplyReceipt): void {
    if (receipt.command_id !== pending.command || receipt.expected_revision !== pending.revision) { this.failed('persist', { code: 'config_receipt_identity_mismatch' }); return; }
    if (receipt.outcome === 'applied' && receipt.resulting_revision === pending.revision! + 1) {
      this.current = { revision: receipt.resulting_revision, preference: pending.choice };
      this.report({ level: 'info', event: 'onboarding.accessibility_saved', surface: 'onboarding', operation_id: pending.command, fields: { revision: receipt.resulting_revision, preference: pending.choice } });
      this.pending = undefined; this.error = ''; this.delay = 250;
      if (this.queued && this.queued !== pending.choice) this.pending = { choice: this.queued, command: this.mint(), revision: this.current.revision, baseline: pending.choice };
      this.queued = undefined; this.publish(); return;
    }
    if (receipt.outcome === 'rejected') pending.rejected = true;
    this.failed('persist', { code: receipt.error_code ?? receipt.outcome });
  }
}
