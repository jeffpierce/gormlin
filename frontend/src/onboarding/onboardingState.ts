import type { ConfigApplyReceipt, ConfigView, OnboardingPreference, RequestPolicyClient } from '../bridge/configClient';
import type { UIEventInput } from '../bridge/uiEventClient';
import { causeWords } from './onboardingCauseWords';

export type OnboardingChoice = Exclude<OnboardingPreference, ''>;
export interface OnboardingState {
  readonly phase: 'checking' | 'setup' | 'workspace';
  readonly error: string;
  readonly revision?: number;
  readonly preference?: OnboardingPreference;
  readonly persisting: boolean;
}
interface PendingChoice {
  choice: OnboardingChoice;
  command: string;
  revision?: number;
  baseline?: OnboardingPreference;
  rejected?: boolean;
  rebased?: boolean;
}
interface Dependencies {
  client: Pick<RequestPolicyClient, 'readConfig' | 'applyConfig'>;
  report: (event: UIEventInput) => void;
  mint?: () => string;
}
const terminal = (value: OnboardingPreference): boolean => value === 'completed' || value === 'skipped';
/** First run is done when its marker says so, or when the provider graph already holds an account: a profile that
 * predates the plain-file homes lost its marker with the ledger (deleted, nothing imported; the project lead, 2026-10-27), and its
 * accounts are the evidence that setup happened. Only a profile with no account and no marker gets first run. */
const setupDone = (current: { readonly preference: OnboardingPreference; readonly accounts: number }): boolean =>
  terminal(current.preference) || current.accounts > 0;
function classifiedCause(value: unknown): string {
  const row = typeof value === 'object' && value !== null ? value as Record<string, unknown> : {};
  const nested = typeof row.underlying_cause === 'object' && row.underlying_cause !== null ? row.underlying_cause as Record<string, unknown> : {};
  const cause = row.cause_type ?? nested.type ?? row.code;
  return typeof cause === 'string' && /^[a-zA-Z0-9_-]{1,96}$/.test(cause) ? cause : value instanceof Error ? 'config_reply_invalid' : 'config_transport_unavailable';
}

/**
 * One mounted workspace keeps the identity of a possibly committed write. It makes one attempt per action: a failure is
 * shown with the host's cause and an explicit Retry (retry()), and nothing is retried automatically. Completion is a
 * preference, never admission.
 *
 * A stale revision (ERR-CONFIG-STALE) is optimistic-concurrency CAS, not a failure: Gormlin itself writes several setup
 * settings close together. The protocol is: read the newer revision once; if the field this edit sets is unchanged there,
 * re-apply the same intent onto it once as a fresh command (INFO config.write_rebased); if it changed, that is a real
 * conflict, shown with Retry (INFO config.write_conflict). A second stale after a rebase is shown as a failure. It never loops.
 */
export class OnboardingStateOwner {
  private current?: { revision: number; preference: OnboardingPreference; accounts: number };
  private accountReported = false;
  private pending?: PendingChoice;
  private queued?: OnboardingChoice;
  private workspace = false;
  private opened = false;
  private refresh = false;
  private alive = false;
  private ready = false;
  private epoch = 0;
  private working = false;
  private rerun = false;
  private override = false;
  private listener?: (state: OnboardingState) => void;
  private error = '';
  private readonly mint: () => string;
  constructor(private readonly dependencies: Dependencies) { this.mint = dependencies.mint ?? (() => crypto.randomUUID()); }
  snapshot(): OnboardingState {
    return { phase: this.opened ? 'setup' : this.workspace ? 'workspace' : this.current ? setupDone(this.current) ? 'workspace' : 'setup' : 'checking',
      error: this.error, revision: this.current?.revision, preference: this.current?.preference, persisting: this.pending !== undefined };
  }
  start(listener: (state: OnboardingState) => void): void { this.alive = true; this.epoch += 1; this.working = false; this.rerun = false; this.listener = listener; this.publish(); void this.run(); }
  stop(): void { this.alive = false; this.epoch += 1; this.listener = undefined; }
  setReady(ready: boolean): void { this.ready = ready; if (ready) void this.run(); }
  /** Observe host changes without retrying or replacing an outstanding choice. */
  configChanged(): void {
    if (this.pending) return;
    this.refresh = true;
    if (this.working) this.rerun = true;
    else void this.run();
  }
  /** The operator's Retry: read again, and resend a pending choice with its same command id (or rebase it after a stale refusal). */
  retry(): void { this.override = true; if (this.pending) this.pending.rebased = false; this.refresh = true; void this.run(); }
  open(): void { this.opened = true; this.refresh = true; this.publish(); void this.run(); }
  finish(choice: OnboardingChoice): void {
    this.workspace = true; this.opened = false;
    // A new explicit choice queues behind an unknown prior command. Never lose
    // the identity needed to reconcile a possibly committed write.
    if (this.pending) this.queued = choice;
    else this.pending = { choice, command: this.mint(), revision: this.current?.revision, baseline: this.current?.preference };
    this.publish(); void this.run();
  }
  private publish(): void { if (this.alive) this.listener?.(this.snapshot()); }
  private report(event: string, cause?: string, extra: Record<string, string | number | boolean | null> = {}): void {
    this.dependencies.report({ level: cause ? 'warn' : 'info', event, surface: 'onboarding', ...(cause ? { cause } : {}),
      operation_id: this.pending?.command, fields: { revision: this.pending?.revision ?? this.current?.revision ?? null, observed_revision: this.current?.revision ?? null, ...extra } });
  }
  private failed(stage: 'read' | 'persist', value: unknown): void {
    const cause = classifiedCause(value);
    this.error = `Setup preference could not be ${stage === 'read' ? 'read' : 'saved'}: ${causeWords(cause)}.${this.workspace ? ' Chat is open for this session.' : ''}`;
    this.report(`onboarding.${stage}_failed`, cause);
    this.publish();
  }
  private valid(epoch: number): boolean { return this.alive && epoch === this.epoch; }
  private async observe(epoch: number): Promise<boolean> {
    this.refresh = false;
    const view: ConfigView = await this.dependencies.client.readConfig();
    if (!this.valid(epoch)) return false;
    this.current = { revision: view.revision, preference: view.general.onboarding, accounts: view.accounts.length };
    if (!terminal(this.current.preference) && this.current.accounts > 0 && !this.accountReported) {
      // Why first run did not show: once per session, with the evidence that stood in for the missing marker.
      this.accountReported = true;
      this.report('onboarding.marker_absent_accounts_present', undefined, { accounts: this.current.accounts, marker: this.current.preference || 'absent' });
    }
    // A successful read is the only automatic path into setup.
    if (!this.pending) this.error = '';
    this.publish(); return true;
  }
  private async run(): Promise<void> {
    if (!this.alive || !this.ready || this.working) return;
    this.working = true; const epoch = this.epoch; let stage: 'read' | 'persist' = 'read';
    try {
      let pending = this.pending;
      if (!this.current || !pending && this.refresh || pending && (pending.rejected || pending.revision === undefined)) {
        if (!await this.observe(epoch)) return;
      }
      if (!this.valid(epoch)) return;
      pending = this.pending;
      if (!pending) return;
      if (pending.rejected) {
        // A rejected receipt proves no commit. The newer revision was just read. If the field this edit sets changed there,
        // that is a real conflict: show it, keep the choice, and let the operator's Retry apply it on top.
        if (this.current!.preference !== pending.baseline && !this.override) {
          this.error = `Setup preference was changed by another edit (now "${this.current!.preference}"). Your choice was not applied; Retry applies it on top.`;
          this.report('config.write_conflict', undefined, { field: 'general.onboarding', stale_revision: pending.revision ?? null, current_revision: this.current!.revision });
          this.publish(); return;
        }
        const staleRevision = pending.revision ?? null;
        pending = { choice: this.queued ?? pending.choice, command: this.mint(), revision: this.current!.revision, baseline: this.current!.preference, rebased: true };
        this.pending = pending; this.queued = undefined; this.error = '';
        this.report('config.write_rebased', undefined, { field: 'general.onboarding', stale_revision: staleRevision, new_revision: this.current!.revision });
      }
      if (pending.revision === undefined) { pending.revision = this.current!.revision; pending.baseline = this.current!.preference; }
      stage = 'persist';
      const receipt = await this.dependencies.client.applyConfig({ command_id: pending.command, expected_revision: pending.revision,
        patch: { general: { onboarding: pending.choice } } });
      if (!this.valid(epoch)) return;
      this.received(pending, receipt);
    } catch (cause) {
      if (this.valid(epoch)) {
        // A typed stale refusal is a proven noncommit: rebase once (see the class comment). Transport failure and
        // unknown outcome retain the exact command and expected revision.
        if (stage === 'persist' && classifiedCause(cause) === 'ERR-CONFIG-STALE' && this.pending) {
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
  private received(pending: PendingChoice, receipt: ConfigApplyReceipt): void {
    if (receipt.outcome === 'applied' && receipt.resulting_revision !== null) {
      this.current = { revision: receipt.resulting_revision, preference: pending.choice, accounts: this.current?.accounts ?? 0 };
      this.report('onboarding.persisted'); this.pending = undefined; this.error = '';
      if (this.queued && this.queued !== pending.choice) this.pending = { choice: this.queued, command: this.mint(), revision: this.current.revision, baseline: pending.choice };
      this.queued = undefined; this.rerun = this.pending !== undefined; this.publish(); return;
    }
    if (receipt.outcome === 'rejected') pending.rejected = true;
    if (receipt.outcome === 'rejected' && receipt.error_code === 'ERR-CONFIG-STALE' && !pending.rebased) { this.rerun = true; return; }
    this.failed('persist', { code: receipt.error_code ?? receipt.outcome });
  }
}
