import type { ConfigApplyReceipt, ConfigView, OnboardingPreference, RequestPolicyClient } from '../bridge/requestPolicyWire';
import type { UIEventInput } from '../bridge/uiEventWire';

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
}
interface Dependencies {
  client: Pick<RequestPolicyClient, 'readConfig' | 'applyConfig'>;
  report: (event: UIEventInput) => void;
  mint?: () => string;
}
const terminal = (value: OnboardingPreference): boolean => value === 'completed' || value === 'skipped';
function classifiedCause(value: unknown): string {
  const row = typeof value === 'object' && value !== null ? value as Record<string, unknown> : {};
  const nested = typeof row.underlying_cause === 'object' && row.underlying_cause !== null ? row.underlying_cause as Record<string, unknown> : {};
  const cause = row.cause_type ?? nested.type ?? row.code;
  return typeof cause === 'string' && /^[a-zA-Z0-9_-]{1,96}$/.test(cause) ? cause : value instanceof Error ? 'config_reply_invalid' : 'config_transport_unavailable';
}

/** One mounted workspace owns retries. Completion is a preference, never admission. */
export class OnboardingStateOwner {
  private current?: { revision: number; preference: OnboardingPreference };
  private pending?: PendingChoice;
  private queued?: OnboardingChoice;
  private workspace = false;
  private opened = false;
  private refresh = false;
  private alive = false;
  private ready = false;
  private epoch = 0;
  private working = false;
  private delay = 250;
  private timer?: ReturnType<typeof setTimeout>;
  private listener?: (state: OnboardingState) => void;
  private error = '';
  private readonly mint: () => string;
  constructor(private readonly dependencies: Dependencies) { this.mint = dependencies.mint ?? (() => crypto.randomUUID()); }
  snapshot(): OnboardingState {
    return { phase: this.opened ? 'setup' : this.workspace ? 'workspace' : this.current ? terminal(this.current.preference) ? 'workspace' : 'setup' : 'checking',
      error: this.error, revision: this.current?.revision, preference: this.current?.preference, persisting: this.pending !== undefined };
  }
  start(listener: (state: OnboardingState) => void): void { this.alive = true; this.epoch += 1; this.listener = listener; this.publish(); this.wake(); }
  stop(): void { this.alive = false; this.epoch += 1; this.listener = undefined; if (this.timer !== undefined) clearTimeout(this.timer); this.timer = undefined; }
  setReady(ready: boolean): void { this.ready = ready; if (ready) this.wake(); }
  open(): void { this.opened = true; this.refresh = true; this.publish(); this.wake(); }
  finish(choice: OnboardingChoice): void {
    this.workspace = true; this.opened = false;
    // A new explicit choice queues behind an unknown prior command. Never lose
    // the identity needed to reconcile a possibly committed write.
    if (this.pending) this.queued = choice;
    else this.pending = { choice, command: this.mint(), revision: this.current?.revision, baseline: this.current?.preference };
    this.publish(); this.wake();
  }
  private publish(): void { if (this.alive) this.listener?.(this.snapshot()); }
  private wake(): void { if (this.timer !== undefined) clearTimeout(this.timer); this.timer = undefined; void this.run(); }
  private schedule(): void {
    if (!this.alive || !this.ready || this.timer !== undefined || (!this.pending && this.current && !this.refresh)) return;
    this.timer = setTimeout(() => { this.timer = undefined; void this.run(); }, this.delay);
  }
  private report(event: string, cause?: string): void {
    this.dependencies.report({ level: cause ? 'warn' : 'info', event, surface: 'onboarding', ...(cause ? { cause } : {}),
      operation_id: this.pending?.command, fields: { revision: this.pending?.revision ?? this.current?.revision ?? null, observed_revision: this.current?.revision ?? null, retry_ms: this.delay } });
  }
  private failed(stage: 'read' | 'persist', value: unknown): void {
    const cause = classifiedCause(value);
    this.error = `Setup preference could not be ${stage === 'read' ? 'read' : 'saved'} (${cause}). Retrying automatically${this.workspace ? '; Chat is open for this session' : ''}.`;
    this.report(`onboarding.${stage}_failed`, cause);
    this.delay = Math.min(10_000, this.delay * 2); this.publish();
  }
  private valid(epoch: number): boolean { return this.alive && epoch === this.epoch; }
  private async observe(epoch: number): Promise<boolean> {
    const view: ConfigView = await this.dependencies.client.readConfig();
    if (!this.valid(epoch)) return false;
    this.current = { revision: view.revision, preference: view.general.onboarding };
    this.refresh = false; this.delay = 250;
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
        // A rejected receipt proves no commit. Re-read before creating a new
        // command; preserve a later writer's changed preference, including '' .
        if (this.current!.preference !== pending.baseline) {
          this.report('onboarding.preference_changed'); this.pending = undefined; this.queued = undefined; this.error = ''; this.publish(); return;
        }
        pending = { choice: this.queued ?? pending.choice, command: this.mint(), revision: this.current!.revision, baseline: this.current!.preference };
        this.pending = pending; this.queued = undefined;
      }
      if (pending.revision === undefined) { pending.revision = this.current!.revision; pending.baseline = this.current!.preference; }
      stage = 'persist';
      const receipt = await this.dependencies.client.applyConfig({ command_id: pending.command, expected_revision: pending.revision,
        patch: { general: { onboarding: pending.choice } } });
      if (!this.valid(epoch)) return;
      this.received(pending, receipt);
    } catch (cause) {
      if (this.valid(epoch)) {
        // A typed stale refusal is a proven noncommit. Transport failure and
        // unknown outcome retain the exact command and expected revision.
        if (stage === 'persist' && classifiedCause(cause) === 'ERR-CONFIG-STALE' && this.pending) {
          this.pending.rejected = true;
          this.error = '';
          this.delay = 250;
          this.report('onboarding.persist_rebase');
          this.publish();
        } else this.failed(stage, cause);
      }
    } finally { this.working = false; this.schedule(); }
  }
  private received(pending: PendingChoice, receipt: ConfigApplyReceipt): void {
    if (receipt.command_id !== pending.command || receipt.expected_revision !== pending.revision) {
      this.failed('persist', { code: 'config_receipt_identity_mismatch' }); return;
    }
    if (receipt.outcome === 'applied' && receipt.resulting_revision === pending.revision! + 1) {
      this.current = { revision: receipt.resulting_revision, preference: pending.choice };
      this.report('onboarding.persisted'); this.pending = undefined; this.error = ''; this.delay = 250;
      if (this.queued && this.queued !== pending.choice) this.pending = { choice: this.queued, command: this.mint(), revision: this.current.revision, baseline: pending.choice };
      this.queued = undefined; this.publish(); return;
    }
    if (receipt.outcome === 'rejected') pending.rejected = true;
    if (receipt.outcome === 'rejected' && receipt.error_code === 'ERR-CONFIG-STALE') {
      this.error = '';
      this.delay = 250;
      this.report('onboarding.persist_rebase');
      this.publish();
      return;
    }
    this.failed('persist', { code: receipt.error_code ?? (receipt.outcome === 'applied' ? 'config_receipt_revision_mismatch' : receipt.outcome) });
  }
}
