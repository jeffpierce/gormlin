import type { ConfigApplyReceipt, PageAccessibilityPolicy, RequestPolicyClient } from '../bridge/configClient';
import type { UIEventInput } from '../bridge/uiEventClient';
import { setupCause } from './setupDiagnostics';

type Choice = Exclude<PageAccessibilityPolicy, ''>;
interface Pending { choice: Choice; command: string; revision?: number; baseline?: PageAccessibilityPolicy; rejected?: boolean }
export interface PageAccessibilityState { readonly loaded: boolean; readonly version: number; readonly preference?: PageAccessibilityPolicy; readonly revision?: number; readonly persisting: boolean; readonly error: string }
/**
 * Shares the actual config authority. It makes one attempt per action: a failure is shown with the host's cause and an
 * explicit Retry (read()), and nothing is retried automatically.
 */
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
  private listener?: (state: PageAccessibilityState) => void;
  constructor(private readonly client: Pick<RequestPolicyClient, 'readConfig' | 'applyConfig'>, private readonly report: (event: UIEventInput) => void, private readonly mint = () => crypto.randomUUID()) {}
  snapshot(): PageAccessibilityState { return { loaded: Boolean(this.current), version: this.version, preference: this.current?.preference, revision: this.current?.revision, persisting: Boolean(this.pending), error: this.error }; }
  start(listener: (state: PageAccessibilityState) => void): void { this.alive = true; this.epoch += 1; this.listener = listener; this.publish(); void this.run(); }
  stop(): void { this.alive = false; this.epoch += 1; this.listener = undefined; }
  setReady(ready: boolean): void { this.ready = ready; if (ready) void this.run(); }
  /** The operator's Retry: read again, and resend a pending choice with its same command id (or rebase it after a stale refusal). */
  read(): void { this.refresh = true; void this.run(); }
  choose(choice: Choice): void {
    if (this.pending) this.queued = choice;
    else this.pending = { choice, command: this.mint(), revision: this.current?.revision, baseline: this.current?.preference };
    this.publish(); void this.run();
  }
  private publish(): void { if (this.alive) this.listener?.(this.snapshot()); }
  private failed(stage: string, value: unknown): void {
    const cause = setupCause(value); this.error = `Accessibility preference could not be ${stage === 'read' ? 'read' : 'saved'} (${cause}).`;
    this.report({ level: 'warn', event: `onboarding.accessibility_${stage}_failed`, cause, surface: 'onboarding', operation_id: this.pending?.command,
      fields: { revision: this.pending?.revision ?? this.current?.revision ?? null } });
    this.publish();
  }
  private valid(epoch: number): boolean { return this.alive && epoch === this.epoch; }
  private async run(): Promise<void> {
    if (!this.alive || !this.ready || this.working) return;
    this.working = true; const epoch = this.epoch; let stage = 'read';
    try {
      if (!this.current || this.refresh || this.pending && (this.pending.rejected || this.pending.revision === undefined)) {
        const view = await this.client.readConfig(); if (!this.valid(epoch)) return;
        this.current = { revision: view.revision, preference: view.general.page_accessibility_policy }; this.version += 1;
        this.refresh = false; if (!this.pending) this.error = ''; this.publish();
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
    } finally { this.working = false; }
  }
  private received(pending: Pending, receipt: ConfigApplyReceipt): void {
    if (receipt.outcome === 'applied' && receipt.resulting_revision !== null) {
      this.current = { revision: receipt.resulting_revision, preference: pending.choice };
      this.report({ level: 'info', event: 'onboarding.accessibility_saved', surface: 'onboarding', operation_id: pending.command, fields: { revision: receipt.resulting_revision, preference: pending.choice } });
      this.pending = undefined; this.error = '';
      if (this.queued && this.queued !== pending.choice) this.pending = { choice: this.queued, command: this.mint(), revision: this.current.revision, baseline: pending.choice };
      this.queued = undefined; this.publish(); return;
    }
    if (receipt.outcome === 'rejected') pending.rejected = true;
    this.failed('persist', { code: receipt.error_code ?? receipt.outcome });
  }
}
