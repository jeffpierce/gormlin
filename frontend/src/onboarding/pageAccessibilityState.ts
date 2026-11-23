import type { ConfigApplyReceipt, PageAccessibilityPolicy, RequestPolicyClient } from '../bridge/configClient';
import type { UIEventInput } from '../bridge/uiEventClient';
import { setupCause } from './setupDiagnostics';

type Choice = Exclude<PageAccessibilityPolicy, ''>;
interface Pending { choice: Choice; command: string; revision?: number; baseline?: PageAccessibilityPolicy; rejected?: boolean; rebased?: boolean }
export interface PageAccessibilityState { readonly loaded: boolean; readonly version: number; readonly preference?: PageAccessibilityPolicy; readonly revision?: number; readonly persisting: boolean; readonly error: string }
/**
 * Shares the actual config authority. It makes one attempt per action: a failure is shown with the host's cause and an
 * explicit Retry (read()), and nothing is retried automatically.
 *
 * A stale revision (ERR-CONFIG-STALE) is optimistic-concurrency CAS, not a failure: Gormlin itself writes several setup
 * settings close together. The protocol is: read the newer revision once; if the field this edit sets is unchanged there,
 * re-apply the same intent onto it once as a fresh command (INFO config.write_rebased); if it changed, that is a real
 * conflict, shown with Retry (INFO config.write_conflict). A second stale after a rebase is shown as a failure. It never loops.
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
  private rerun = false;
  private override = false;
  private refresh = false;
  private error = '';
  private listener?: (state: PageAccessibilityState) => void;
  constructor(private readonly client: Pick<RequestPolicyClient, 'readConfig' | 'applyConfig'>, private readonly report: (event: UIEventInput) => void, private readonly mint = () => crypto.randomUUID()) {}
  snapshot(): PageAccessibilityState { return { loaded: Boolean(this.current), version: this.version, preference: this.current?.preference, revision: this.current?.revision, persisting: Boolean(this.pending), error: this.error }; }
  start(listener: (state: PageAccessibilityState) => void): void { this.alive = true; this.epoch += 1; this.working = false; this.rerun = false; this.listener = listener; this.publish(); void this.run(); }
  stop(): void { this.alive = false; this.epoch += 1; this.listener = undefined; }
  setReady(ready: boolean): void { this.ready = ready; if (ready) void this.run(); }
  /** The operator's Retry: read again, and resend a pending choice with its same command id (or rebase it after a stale refusal). */
  read(): void { this.override = true; if (this.pending) this.pending.rebased = false; this.refresh = true; void this.run(); }
  /** The config changed elsewhere (a push): re-read it, unless a choice of ours is still being saved, which the stale-revision protocol below settles. */
  follow(): void {
    if (this.pending) { this.report({ level: 'info', event: 'onboarding.accessibility_push_read_skipped', surface: 'onboarding', operation_id: this.pending.command, fields: { cause: 'choice_pending' } }); return; }
    this.refresh = true; if (this.working) this.rerun = true; else void this.run();
  }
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
        // The newer revision was just read. If the field this edit sets changed there, that is a real conflict: show it,
        // keep the choice, and let the operator's Retry apply it on top.
        if (this.current!.preference !== pending.baseline && !this.override) {
          this.error = `Accessibility preference was changed by another edit (now "${this.current!.preference}"). Your choice was not applied; Retry applies it on top.`;
          this.report({ level: 'info', event: 'config.write_conflict', surface: 'onboarding', operation_id: pending.command, fields: { field: 'general.page_accessibility_policy', stale_revision: pending.revision ?? null, current_revision: this.current!.revision } });
          this.publish(); return;
        }
        const staleRevision = pending.revision ?? null;
        pending = { choice: this.queued ?? pending.choice, command: this.mint(), revision: this.current!.revision, baseline: this.current!.preference, rebased: true };
        this.pending = pending; this.queued = undefined; this.error = '';
        this.report({ level: 'info', event: 'config.write_rebased', surface: 'onboarding', operation_id: pending.command, fields: { field: 'general.page_accessibility_policy', stale_revision: staleRevision, new_revision: this.current!.revision } });
      }
      if (pending.revision === undefined) { pending.revision = this.current!.revision; pending.baseline = this.current!.preference; }
      stage = 'persist';
      const receipt = await this.client.applyConfig({ command_id: pending.command, expected_revision: pending.revision, patch: { general: { page_accessibility_policy: pending.choice } } });
      if (this.valid(epoch)) this.received(pending, receipt);
    } catch (cause) {
      if (this.valid(epoch)) {
        if (stage === 'persist' && setupCause(cause) === 'ERR-CONFIG-STALE' && this.pending) {
          this.pending.rejected = true;
          if (!this.pending.rebased) { this.rerun = true; return; }
        }
        this.failed(stage, cause);
      }
    } finally {
      if (epoch !== this.epoch) return;
      this.working = false; this.override = false;
      if (this.rerun) { this.rerun = false; void this.run(); }
    }
  }
  private received(pending: Pending, receipt: ConfigApplyReceipt): void {
    if (receipt.outcome === 'applied' && receipt.resulting_revision !== null) {
      this.current = { revision: receipt.resulting_revision, preference: pending.choice };
      this.report({ level: 'info', event: 'onboarding.accessibility_saved', surface: 'onboarding', operation_id: pending.command, fields: { revision: receipt.resulting_revision, preference: pending.choice } });
      this.pending = undefined; this.error = '';
      if (this.queued && this.queued !== pending.choice) this.pending = { choice: this.queued, command: this.mint(), revision: this.current.revision, baseline: pending.choice };
      this.queued = undefined; this.rerun = this.pending !== undefined; this.publish(); return;
    }
    if (receipt.outcome === 'rejected') pending.rejected = true;
    if (receipt.outcome === 'rejected' && receipt.error_code === 'ERR-CONFIG-STALE' && !pending.rebased) { this.rerun = true; return; }
    this.failed('persist', { code: receipt.error_code ?? receipt.outcome });
  }
}
