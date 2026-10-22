import type { HostClient } from '../bridge/client';
import type { ConversationModelDefault } from '../bridge/conversationModelChoiceRequests';
import { sameRouteModelSelection, type RouteModelChoice } from '../bridge/routeModelChoiceWire';
import type { UIEventInput } from '../bridge/uiEventWire';
import { setupCause } from './setupDiagnostics';

interface Pending { choice: RouteModelChoice; command: string; baseline?: number; uncertain?: boolean }
export interface ModelDefaultState { readonly loaded: boolean; readonly current?: ConversationModelDefault; readonly persisting: boolean; readonly error: string }
const MAX_ATTEMPTS = 12;
const CALL_DEADLINE_MS = 20_000;
type Client = Pick<HostClient, 'conversationModelDefaultRead' | 'conversationModelDefaultSet'>;
/** One mounted workspace keeps a selected semantic route through lost replies. */
export class ModelDefaultOwner {
  private current?: ConversationModelDefault;
  private pending?: Pending;
  private queued?: RouteModelChoice;
  private alive = false;
  private ready = false;
  private epoch = 0;
  private working = false;
  private refresh = false;
  private error = '';
  private delay = 250;
  private attempts = 0;
  private exhausted = false;
  private timer?: ReturnType<typeof setTimeout>;
  private listener?: (state: ModelDefaultState) => void;
  constructor(private readonly client: Client, private readonly report: (event: UIEventInput) => void, private readonly mint = () => crypto.randomUUID()) {}
  snapshot(): ModelDefaultState { return { loaded: Boolean(this.current), current: this.current, persisting: Boolean(this.pending), error: this.error }; }
  start(listener: (state: ModelDefaultState) => void): void { this.alive = true; this.epoch += 1; this.working = false; this.listener = listener; this.publish(); this.wake(); }
  stop(): void { this.alive = false; this.epoch += 1; this.working = false; this.listener = undefined; this.clear(); }
  setReady(ready: boolean): void { this.ready = ready; if (ready) this.wake(); }
  read(): void { this.refresh = true; this.rearm(); this.wake(); }
  private rearm(): void { this.attempts = 0; this.exhausted = false; this.delay = 250; }
  choose(choice: RouteModelChoice): void {
    const copied = { ...choice };
    if (this.pending && !this.exhausted) this.queued = copied;
    else this.pending = { choice: copied, command: this.mint(), baseline: this.current?.revision };
    this.rearm(); this.publish(); this.wake();
  }
  private publish(): void { if (this.alive) this.listener?.(this.snapshot()); }
  private clear(): void { if (this.timer !== undefined) clearTimeout(this.timer); this.timer = undefined; }
  private wake(): void { this.clear(); void this.run(); }
  private schedule(): void {
    if (!this.alive || !this.ready || this.exhausted || this.timer !== undefined || this.current && !this.pending && !this.refresh) return;
    this.timer = setTimeout(() => { this.timer = undefined; void this.run(); }, this.delay);
  }
  private failed(stage: string, value: unknown): void {
    const cause = setupCause(value); const verb = stage === 'read' ? 'read' : 'saved'; this.attempts += 1;
    const wait = this.delay; this.delay = Math.min(10_000, this.delay * 2);
    if (this.attempts >= MAX_ATTEMPTS) {
      this.exhausted = true; this.clear();
      this.error = `Starting model could not be ${verb} (${cause}). Automatic retries stopped after ${this.attempts} attempts. Choose the model again or reopen setup to try again.`;
      this.report({ level: 'error', event: `onboarding.model_${stage}_exhausted`, cause, surface: 'onboarding', operation_id: this.pending?.command,
        fields: { revision: this.current?.revision ?? null, attempts: this.attempts } });
    } else {
      this.error = `Starting model could not be ${verb} (${cause}). Retrying automatically (attempt ${this.attempts + 1} of ${MAX_ATTEMPTS}).`;
      this.report({ level: 'warn', event: `onboarding.model_${stage}_failed`, cause, surface: 'onboarding', operation_id: this.pending?.command,
        fields: { revision: this.current?.revision ?? null, retry_ms: wait, attempts: this.attempts } });
    }
    this.publish();
  }
  /** A call that never settles must not wedge the owner; it counts as a failed attempt. */
  private bounded<T>(call: Promise<T>): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      const timer = setTimeout(() => reject({ code: 'owner_call_deadline' }), CALL_DEADLINE_MS);
      call.then((value) => { clearTimeout(timer); resolve(value); }, (cause: unknown) => { clearTimeout(timer); reject(cause); });
    });
  }
  private valid(epoch: number): boolean { return this.alive && epoch === this.epoch; }
  private complete(pending: Pending, observed: ConversationModelDefault): void {
    const recovered = this.attempts > 0;
    this.current = observed; this.pending = undefined; this.error = ''; this.rearm();
    // A recovery after failures is reported at warn so it rides the durable outbox like the failure did.
    this.report({ level: recovered ? 'warn' : 'info', event: 'onboarding.model_saved', surface: 'onboarding', operation_id: pending.command,
      fields: { recovered, revision: observed.revision, route: pending.choice.route_instance_id, model: pending.choice.vendor_model_id, mode: pending.choice.execution_mode } });
    if (this.queued && !sameRouteModelSelection(this.queued, pending.choice)) this.pending = { choice: this.queued, command: this.mint(), baseline: observed.revision };
    this.queued = undefined; this.publish();
  }
  private async run(): Promise<void> {
    if (!this.alive || !this.ready || this.working || this.exhausted) return;
    this.working = true; const epoch = this.epoch; let stage = this.pending ? 'persist' : 'read';
    if (this.attempts > 0) this.report({ level: 'warn', event: `onboarding.model_${stage}_retry`, surface: 'onboarding', operation_id: this.pending?.command,
      fields: { attempt: this.attempts + 1, max_attempts: MAX_ATTEMPTS, revision: this.current?.revision ?? null } });
    try {
      stage = 'read';
      if (!this.current || this.refresh || this.pending?.uncertain) {
        const observed = await this.bounded(this.client.conversationModelDefaultRead()); if (!this.valid(epoch)) return;
        this.current = observed; this.refresh = false; if (!this.pending) this.error = ''; this.publish();
        const pending = this.pending;
        if (pending?.uncertain && observed.route_model && sameRouteModelSelection(observed.route_model, pending.choice)) { this.complete(pending, observed); return; }
        if (pending?.uncertain && pending.baseline !== undefined && observed.revision > pending.baseline) {
          this.pending = undefined; this.queued = undefined; this.error = 'The current starting model changed in another edit. That choice has been preserved.';
          this.report({ level: 'info', event: 'onboarding.model_changed', surface: 'onboarding', operation_id: pending.command, fields: { revision: observed.revision } });
          this.publish(); return;
        }
      }
      const pending = this.pending; if (!pending || !this.valid(epoch)) return;
      pending.baseline ??= this.current!.revision; stage = 'persist';
      const saved = await this.bounded(this.client.conversationModelDefaultSet(pending.choice, pending.command));
      if (!this.valid(epoch)) return;
      if (!saved.route_model || !sameRouteModelSelection(saved.route_model, pending.choice)) throw { code: 'model_default_identity_mismatch' };
      this.complete(pending, saved);
    } catch (cause) {
      if (this.valid(epoch)) { if (stage === 'persist' && this.pending) this.pending.uncertain = true; this.failed(stage, cause); }
    } finally { if (epoch === this.epoch) this.working = false; this.schedule(); }
  }
}
