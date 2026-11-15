import type { HostClient, HostReady } from '../bridge/client';
import type { LocalModelSnapshot } from '../bridge/generated/onboardingLocal.gen';
import type { OllamaSetupConsent, OllamaSetupJob, OllamaSetupResource } from '../bridge/onboardingLocalClient';
import type { UIEventInput } from '../bridge/uiEventClient';
import { subscribeStateTopic } from '../bridge/stateTopic';
import { ollamaSetupCauseText, setupCause } from './setupDiagnostics';
import { mergePartialSetupJobs } from './ollamaSetupPartial';
import { cleanupReadyScope, cleanupScope, evidenceFromCheck, evidenceIsCurrent, type CleanupEvidence } from './ollamaSetupCleanupEvidence';
import { SETUP_PENDING_SCOPE_LIMIT, SetupPendingScopes, type SetupPendingKind, type SetupPendingScope } from './setupPendingScopes';
import { checkSavedSetup, savedSetupMatches } from './setupPendingRecovery';
import { definiteStartRefusal, ollamaSetupAction, ollamaSetupConfigurationError, ollamaSetupRunning, setupJobNeedsReview, setupJobPersistencePending } from './ollamaSetupFacts';
export { ollamaSetupAction, ollamaSetupConfigurationError, ollamaSetupContinueLabel, ollamaSetupReady, ollamaSetupRunning, setupJobNeedsReview, setupJobPersistencePending } from './ollamaSetupFacts';

type Client = Pick<HostClient, 'readOllamaEmbeddingSetup' | 'startOllamaEmbeddingSetup' | 'cancelOllamaEmbeddingSetup' | 'listOllamaSetupJobs' | 'acknowledgeOllamaSetupJob' | 'retryOllamaSetupPersistence' | 'recoverOllamaSetupProcess' | 'checkOllamaOwnedProcessCleanup' | 'subscribeEvents' | 'uiEvent' | 'lastReady' | 'hostState' | 'subscribeHostReady'>;
export interface OllamaSetupView { readonly reply?: LocalModelSnapshot; readonly reading: boolean; readonly error: string; readonly version: number; readonly startUnconfirmed: boolean; readonly cancelUnconfirmed: boolean; readonly recoveryReviewRequired: boolean;
  readonly jobs: readonly OllamaSetupJob[]; readonly staleJobIds: readonly string[]; readonly jobsLoading: boolean; readonly jobsError: string; readonly jobsNextCursor?: string; readonly setupReleasePending: boolean;
  readonly cleanupCheck?: { readonly jobID: string; readonly resourceID: string }; readonly lastCleanupCheck?: { readonly jobID: string; readonly resourceID: string }; readonly cleanupEvidence?: CleanupEvidence; readonly pendingOtherScopes: number; readonly pendingUnqualified: boolean; readonly pendingCapacityFull: boolean; readonly pendingRetainedFull: boolean; readonly pendingReviewRequired: boolean; readonly pendingReviewAvailable: boolean; readonly pendingAttemptReviewAvailable: boolean; readonly pendingRecoveries: readonly { readonly kind: SetupPendingKind; readonly token: number }[]; readonly pendingRecoveryNotice: string }
/** Host operation ownership survives panel changes; the renderer only observes. */
export class OllamaSetupOwner {
  private reply?: LocalModelSnapshot;
  private readonly pending: SetupPendingScopes; private get operationID(): string | undefined { return this.pending.current.operationID; } private set operationID(value: string | undefined) { this.pending.current.operationID = value; } private get startUnconfirmedID(): string | undefined { return this.pending.current.startID; }
  private get startUnconfirmedConsent(): OllamaSetupConsent | undefined { return this.pending.current.startConsent; }
  private snapshotReleasePending = false;
  private jobsReleasePending = false;
  private releaseReviewRequired = false;
  private releaseReviewRequested = false;
  private get cancelUnconfirmedID(): string | undefined { return this.pending.current.cancelID; }
  private reviewedSetupChange?: string;
  private jobs: readonly OllamaSetupJob[] = [];
  private staleJobIds: readonly string[] = [];
  private jobsLoading = false;
  private jobsLoaded = false;
  private jobsComplete = false;
  private jobsError = '';
  private cleanupCheck?: { readonly jobID: string; readonly resourceID: string };
  private lastCleanupCheck?: { readonly jobID: string; readonly resourceID: string };
  private cleanupEvidence?: CleanupEvidence;
  private readyScope?: string; private readyGeneration = 0; private stopReady?: () => void; private scopeBlocked = false; private pendingRecovery?: object; private jobsAction?: object; private pendingRecoveryNotice = ''; private otherReviewRequired = false;
  private jobsNextCursor?: string;
  private jobsSequence = 0;
  private busy = false;
  private refresh = false;
  private error = '';
  private version = 0;
  private epoch = 0;
  private stopPush?: () => void;
  private stopWindow?: () => void;
  private listeners = new Set<(state: OllamaSetupView, urgent?: boolean) => void>();
  constructor(private readonly client: Client, private readonly report: (event: UIEventInput) => void, private readonly mint = () => crypto.randomUUID()) { this.readyScope = cleanupScope(client); this.pending = new SetupPendingScopes(this.readyScope); }
  snapshot(): OllamaSetupView { if (this.cleanupEvidence && !evidenceIsCurrent(this.cleanupEvidence, cleanupScope(this.client), this.jobs, this.staleJobIds)) this.cleanupEvidence = undefined; return { reply: this.reply, reading: this.busy, error: this.error, version: this.version, startUnconfirmed: !this.scopeBlocked && Boolean(this.startUnconfirmedID), cancelUnconfirmed: !this.scopeBlocked && Boolean(this.cancelUnconfirmedID), setupReleasePending: this.snapshotReleasePending || this.jobsReleasePending,
    recoveryReviewRequired: this.scopeBlocked || this.otherReviewRequired || Boolean(this.pendingRecovery || this.jobsAction) || this.releaseReviewRequired || this.snapshotReleasePending || this.jobsReleasePending || this.jobsLoading || !this.jobsLoaded || !this.jobsComplete || Boolean(this.jobsNextCursor) ||
      this.jobs.some((job) => job.blocks_current_action !== false && (setupJobNeedsReview(job) || job.cleanup_unconfirmed || setupJobPersistencePending(job))),
    jobs: this.jobs, staleJobIds: this.staleJobIds, jobsLoading: this.jobsLoading || Boolean(this.pendingRecovery || this.jobsAction), jobsError: this.jobsError, jobsNextCursor: this.jobsNextCursor, cleanupCheck: this.cleanupCheck, lastCleanupCheck: this.lastCleanupCheck, cleanupEvidence: this.cleanupEvidence, pendingOtherScopes: this.scopeBlocked ? this.pending.pendingCount : this.pending.otherPendingCount, pendingUnqualified: this.pending.unqualifiedElsewhere || (this.scopeBlocked && this.pending.current.scope === undefined && this.pending.hasPending()), pendingCapacityFull: this.pending.pendingCount >= SETUP_PENDING_SCOPE_LIMIT && this.pending.otherPendingCount === this.pending.pendingCount, pendingRetainedFull: this.pending.pendingCount >= SETUP_PENDING_SCOPE_LIMIT, pendingReviewRequired: this.otherReviewRequired, pendingReviewAvailable: !this.scopeBlocked && !this.busy && !this.jobsLoading && !this.pendingRecovery && !this.jobsAction && !this.snapshotReleasePending && !this.jobsReleasePending && this.jobsLoaded && this.jobsComplete && !this.jobsNextCursor && Boolean(this.reply?.setup_state?.configured_model && this.reply.endpoint && Number.isSafeInteger(this.reply.config_revision) && this.reply.config_revision > 0) && !this.reply?.operation_error && !ollamaSetupConfigurationError(this.reply) && !this.error, pendingAttemptReviewAvailable: !this.scopeBlocked && !this.busy && !this.jobsLoading && !this.jobsAction && !this.pendingRecovery && !this.cancelUnconfirmedID && !this.snapshotReleasePending && !this.jobsReleasePending && this.jobsLoaded && this.jobsComplete && !this.jobsNextCursor && !this.jobsError && this.pending.pendingCount < SETUP_PENDING_SCOPE_LIMIT, pendingRecoveries: this.pending.recoveries(this.readyScope), pendingRecoveryNotice: this.pendingRecoveryNotice }; }
  subscribe(listener: (state: OllamaSetupView, urgent?: boolean) => void): () => void {
    this.listeners.add(listener); this.stopReady ??= this.client.subscribeHostReady((ready) => this.readyChanged(ready, true)); this.readyChanged(this.client.lastReady(), false); try { listener(this.snapshot()); } catch { try { this.report({ level: 'warn', event: 'ollama.setup_observer_failed', surface: 'shell' }); } catch { /* diagnostics must not block subscription */ } }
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
    let attached = true; return () => { if (!attached) return; attached = false; this.listeners.delete(listener); if (!this.listeners.size) { this.epoch += 1; this.cleanupEvidence = undefined; this.cleanupCheck = undefined; this.pendingRecovery = undefined; this.jobsAction = undefined; this.jobsLoading = false; this.jobsSequence += 1; if (!this.pending.hasPending()) { this.stopReady?.(); this.stopReady = undefined; } this.stopPush?.(); this.stopPush = undefined; this.stopWindow?.(); this.stopWindow = undefined; } };
  }
  private readyChanged(ready: Pick<HostReady, 'endpoint'> | null, urgent: boolean): void {
    const scope = this.client.hostState() === 'host' ? cleanupReadyScope(ready) : undefined; if (scope === this.readyScope && (scope !== undefined || !urgent)) return;
    try { this.pending.select(scope, scope === undefined && urgent); this.scopeBlocked = false; } catch { this.scopeBlocked = true; this.error = 'Setup identity could not be retained. Check again before another action.'; } this.otherReviewRequired = this.pending.otherPendingCount > 0; this.readyScope = scope; this.readyGeneration++; this.reply = undefined; this.pendingRecovery = undefined; this.jobsAction = undefined; this.pendingRecoveryNotice = ''; this.cleanupEvidence = undefined; this.lastCleanupCheck = undefined; this.cleanupCheck = undefined;
    this.jobsSequence++; this.jobs = []; this.staleJobIds = []; this.jobsError = ''; if (!this.scopeBlocked) this.error = ''; this.jobsLoading = false; this.jobsLoaded = false; this.jobsComplete = false; this.jobsNextCursor = undefined;
    try { this.publish(urgent); } finally { if (urgent) this.read(); } }
  private publish(urgent = false): void { const generation = this.readyGeneration; const state = this.snapshot(); this.listeners.forEach((fn) => { if (generation !== this.readyGeneration) return; try { fn(state, urgent); } catch { try { this.report({ level: 'warn', event: 'ollama.setup_observer_failed', surface: 'shell' }); } catch { /* diagnostics must not block other observers */ } } }); }
  private settlePending(record: SetupPendingScope, kind: SetupPendingKind, token: number | undefined): void { if (token !== undefined) this.pending.settle(record, kind, token); if (!this.pending.otherPendingCount) this.otherReviewRequired = false; if (!this.listeners.size && !this.pending.hasPending()) { this.stopReady?.(); this.stopReady = undefined; } }
  reviewOtherPending(): void { if (!this.otherReviewRequired || !this.snapshot().pendingReviewAvailable) return; this.otherReviewRequired = false; this.publish(); }
  private confirmStart(): void { const record = this.pending.current; const token = this.pending.token(record, 'start'); record.startID = undefined; record.startConsent = undefined; this.settlePending(record, 'start', token); } private confirmCancel(): void { const record = this.pending.current; const token = this.pending.token(record, 'cancel'); record.cancelID = undefined; record.cancelCommandID = undefined; this.settlePending(record, 'cancel', token); }
  read(): void { this.refresh = true; void this.observe(); void this.readJobs(); }
  async readJobs(cursor?: string): Promise<void> {
    if (!this.listeners.size || (cursor && this.jobsLoading)) return;
    const sequence = ++this.jobsSequence; this.jobsLoading = true; this.jobsError = ''; this.publish();
    try {
      const page = await this.client.listOllamaSetupJobs(cursor);
      if (!this.listeners.size || sequence !== this.jobsSequence) return;
      if (page.setup_release_pending) {
        this.jobsReleasePending = true; this.jobsLoaded = false; this.jobsComplete = false;
        this.staleJobIds = this.jobs.map((job) => job.job_id);
        this.releaseReviewRequired = true;
        this.jobsNextCursor = undefined;
        this.jobsError = 'Setup history is temporarily unavailable while local coordination finishes. Check again.';
        return;
      }
      this.jobsReleasePending = false; if (page.configuration_error === 'setup_history_unconfirmed') {
        const partial = mergePartialSetupJobs(this.jobs, page.jobs); this.jobs = partial.jobs; this.staleJobIds = partial.staleIds;
        this.jobsNextCursor = undefined; this.jobsLoaded = true; this.jobsComplete = false;
        this.jobsError = 'Setup history could not be fully confirmed. Review the shown recovery items, then check again.';
        return;
      }
      this.jobs = cursor ? [...this.jobs, ...page.jobs] : page.jobs; this.staleJobIds = [];
      this.jobsNextCursor = page.next_cursor; this.jobsLoaded = true; this.jobsComplete = page.total_exact && !page.configuration_error;
      if (!this.scopeBlocked && !page.configuration_error && page.total_exact) { const record = this.pending.current; if (this.startUnconfirmedID && page.jobs.some((job) => savedSetupMatches(job, record, 'start'))) this.confirmStart(); if (this.cancelUnconfirmedID && page.jobs.some((job) => savedSetupMatches(job, record, 'cancel'))) { this.confirmCancel(); if (this.error.startsWith('Cancellation is unconfirmed.')) this.error = ''; } }
      if (page.configuration_error) this.jobsError = 'Current settings are unavailable, so setup history cannot be checked against the target.';
    } catch {
      if (!this.listeners.size || sequence !== this.jobsSequence) return;
      this.jobsLoaded = false; this.jobsComplete = false;
      this.staleJobIds = this.jobs.map((job) => job.job_id);
      this.jobsError = 'Setup history could not be confirmed. Check again before another attempt.';
    } finally { if (sequence === this.jobsSequence) { this.jobsLoading = false; this.publish(); } }
  }
  private jobIsCurrent(job: OllamaSetupJob): boolean { return !this.staleJobIds.includes(job.job_id) && this.jobs.some((item) => item.job_id === job.job_id && item.version === job.version); }
  private async jobAction(send: () => Promise<unknown>, message: string): Promise<void> {
    const generation = this.readyGeneration, epoch = this.epoch, scope = cleanupScope(this.client), action = {}; this.jobsAction = action; this.jobsLoading = true; this.jobsError = ''; this.publish();
    const current = () => Boolean(this.listeners.size && epoch === this.epoch && generation === this.readyGeneration && scope === cleanupScope(this.client) && this.jobsAction === action);
    if (!current()) { if (this.jobsAction === action) { this.jobsAction = undefined; this.jobsLoading = false; this.jobsError = 'The operator changed before the request was sent. Check again.'; this.publish(); } return; }
    let failed = false; try { await send(); } catch { failed = true; } if (!current()) return;
    this.jobsLoading = false; this.refresh = true; void this.observe(); await this.readJobs(); if (!current()) return; this.jobsAction = undefined; if (failed) this.jobsError = message; this.publish();
  }
  async acknowledgeJob(job: OllamaSetupJob): Promise<void> {
    if (!this.listeners.size || this.jobsLoading || this.jobsAction || this.pendingRecovery || !this.jobIsCurrent(job) || !setupJobNeedsReview(job) || setupJobPersistencePending(job)) return;
    await this.jobAction(() => this.client.acknowledgeOllamaSetupJob(job.job_id, job.version), 'The acknowledgement could not be confirmed. Check the refreshed setup history.');
  }
  async retryJobPersistence(job: OllamaSetupJob): Promise<void> {
    if (!this.listeners.size || this.jobsLoading || this.jobsAction || this.pendingRecovery || !this.jobIsCurrent(job) || job.archived || job.persistence_in_flight || !setupJobPersistencePending(job) || ['queued', 'running'].includes(job.operation.status)) return;
    await this.jobAction(() => this.client.retryOllamaSetupPersistence(job.job_id, job.version), 'Saving the setup status could not be confirmed. Check the refreshed setup history.');
  }
  async recoverJobProcess(job: OllamaSetupJob, resource: OllamaSetupResource): Promise<void> {
    const current = this.jobs.find((item) => item.job_id === job.job_id && item.version === job.version); if (!this.listeners.size || this.jobsLoading || this.jobsAction || this.pendingRecovery || !this.jobIsCurrent(job) || job.archived || setupJobPersistencePending(job) ||
      resource.kind !== 'process' || !resource.recovery_available || Boolean(resource.recovery_state) ||
      !current || current.archived || setupJobPersistencePending(current) ||
      !current.resources?.some((item) => item.resource_id === resource.resource_id && item.kind === 'process' && item.recovery_available && !item.recovery_state)) return;
    await this.jobAction(() => this.client.recoverOllamaSetupProcess(job.job_id, resource.resource_id, job.version, this.mint()), 'Process recovery could not be confirmed. Check the refreshed status; it will not be repeated automatically.');
  }
  async checkOwnedProcessCleanup(job: OllamaSetupJob, resource: OllamaSetupResource): Promise<void> {
    const current = this.jobs.find((item) => item.job_id === job.job_id && item.version === job.version); if (!this.listeners.size || this.jobsLoading || this.jobsAction || this.pendingRecovery || !this.jobIsCurrent(job) || job.archived || resource.kind !== 'process' ||
      !resource.cleanup_check_available || resource.cleanup_check_state === 'checking' || !current ||
      !current.resources?.some((item) => item.resource_id === resource.resource_id && item.kind === 'process' && item.cleanup_check_available && item.cleanup_check_state !== 'checking')) return;
    const scope = cleanupScope(this.client); const generation = this.readyGeneration; const epoch = this.epoch; if (!scope || scope !== this.readyScope) { this.jobsError = 'Current operator could not be confirmed. Check again before checking cleanup.'; this.publish(); return; }
    const check = { jobID: job.job_id, resourceID: resource.resource_id }; this.lastCleanupCheck = check; this.cleanupCheck = check; this.cleanupEvidence = undefined; this.jobsLoading = true; this.jobsError = ''; this.publish();
    if (generation !== this.readyGeneration || epoch !== this.epoch || scope !== cleanupScope(this.client)) return; let failed = false; let evidence: CleanupEvidence | undefined;
    try { evidence = evidenceFromCheck(scope, job, resource.resource_id, await this.client.checkOllamaOwnedProcessCleanup(job.job_id, resource.resource_id, job.version)); }
    catch { failed = true; }
    finally {
      if (generation !== this.readyGeneration || epoch !== this.epoch) return;
      this.jobsLoading = false; this.refresh = true; void this.observe(); await this.readJobs();
      if (generation !== this.readyGeneration || epoch !== this.epoch || this.cleanupCheck !== check) return; this.cleanupCheck = undefined; if (evidence && this.listeners.size && evidenceIsCurrent(evidence, cleanupScope(this.client), this.jobs, this.staleJobIds)) this.cleanupEvidence = evidence;
      if (failed && this.listeners.size) this.jobsError = 'The process check could not be confirmed. Check the refreshed status; it will not repeat automatically.';
      this.publish();
    }
  }
  async recoverPreviousPending(kind: SetupPendingKind, token: number): Promise<void> {
    const scope = this.readyScope; const record = this.pending.recovery(scope, kind, token); if (!record || this.scopeBlocked || !this.listeners.size || this.busy || this.jobsLoading || this.jobsAction || this.pendingRecovery) return;
    const generation = this.readyGeneration; const epoch = this.epoch; const attempt = {}; this.pendingRecovery = attempt; this.pendingRecoveryNotice = ''; this.jobsError = ''; this.publish();
    const current = () => Boolean(this.listeners.size && epoch === this.epoch && generation === this.readyGeneration && scope === cleanupScope(this.client) && this.pendingRecovery === attempt && this.pending.recovery(scope, kind, token) === record);
    let confirmed = false; try { if (current()) confirmed = await checkSavedSetup(this.client, record, kind, current); } catch { /* the earlier request remains unconfirmed */ }
    if (!current()) return; this.pendingRecovery = undefined;
    if (confirmed) { if (kind === 'start') { record.startID = undefined; record.startConsent = undefined; } else { record.cancelID = undefined; record.cancelCommandID = undefined; } this.settlePending(record, kind, token); if (!this.pending.otherPendingCount) this.otherReviewRequired = false; this.pendingRecoveryNotice = kind === 'start' ? 'Saved history confirms the earlier setup request was recorded. Its outcome and cleanup may still need review; nothing was repeated.' : 'Saved history confirms a terminal status for the earlier setup. Review it below; nothing was repeated.'; this.read(); }
    else { this.jobsError = 'The earlier request could not be confirmed in saved history. It remains unconfirmed; nothing was repeated.'; this.publish(); }
  }
  review(): void {
    if (this.releaseReviewRequired) this.releaseReviewRequested = true;
    const operation = this.reply?.operation; if (operation?.kind === 'embedding_setup' && operation.status === 'failed' && operation.cause === 'setup_changed') {
      this.reviewedSetupChange = operation.operation_id;
    }
    this.read();
  }
  acknowledgeUnconfirmedStart(): void {
    if (this.scopeBlocked || !this.startUnconfirmedID || this.cancelUnconfirmedID || this.busy) return;
    this.error = 'The setup request remains unconfirmed. Checking saved setup history.';
    if (this.releaseReviewRequired) this.releaseReviewRequested = true;
    this.read();
  }
  async prepareNewAttemptAfterReview(): Promise<void> {
    const record = this.pending.current, token = this.pending.token(record, 'start'); if (!this.startUnconfirmedID || token === undefined || !this.snapshot().pendingAttemptReviewAvailable) return;
    const generation = this.readyGeneration, epoch = this.epoch, scope = cleanupScope(this.client), jobsSequence = this.jobsSequence; this.busy = true; this.publish();
    const current = () => Boolean(this.listeners.size && epoch === this.epoch && generation === this.readyGeneration && jobsSequence === this.jobsSequence && scope === cleanupScope(this.client) && this.pending.current === record && this.pending.isCurrent(record, 'start', token));
    try { if (!current()) return; const reply = await this.client.readOllamaEmbeddingSetup(); if (!current()) { if (epoch === this.epoch && generation === this.readyGeneration && this.pending.isCurrent(record, 'start', token)) this.error = 'Setup history changed while checking. Check again.'; return; }
      if (reply.operation_error || ollamaSetupConfigurationError(reply) || !reply.setup_state?.configured_model || !reply.endpoint || !Number.isSafeInteger(reply.config_revision) || reply.config_revision <= 0 || ollamaSetupRunning(reply) || (reply as LocalModelSnapshot & { setup_release_pending?: boolean }).setup_release_pending) { this.error = 'Current setup could not be confirmed for a new attempt. Check again.'; return; }
      if (!this.pending.parkStart(record, token)) { this.error = 'The earlier setup request changed. Check again.'; return; }
      this.reply = reply; this.error = ''; this.pendingRecoveryNotice = 'The earlier setup request remains unconfirmed. Review the current setup and give separate consent for another attempt.';
    } catch { if (current()) this.error = 'Current setup could not be confirmed for a new attempt. Check again.'; }
    finally { this.busy = false; if (this.listeners.size && (this.refresh || epoch !== this.epoch || generation !== this.readyGeneration)) void this.observe(); else this.publish(); }
  }
  private received(reply: LocalModelSnapshot, releaseReviewForRead = false): void {
    if ((reply as LocalModelSnapshot & { readonly setup_release_pending?: boolean }).setup_release_pending) {
      this.snapshotReleasePending = true; this.releaseReviewRequired = true; if (releaseReviewForRead) this.releaseReviewRequested = false; this.publish(); return;
    }
    this.snapshotReleasePending = false;
    if (ollamaSetupConfigurationError(reply) === 'setup_history_unconfirmed') {
      const op = reply.operation;
      const prior = this.reply?.operation;
      this.reply = this.cancelUnconfirmedID && (op?.operation_id !== this.cancelUnconfirmedID || op.kind !== 'embedding_setup')
        ? { ...reply, operation: prior?.operation_id === this.cancelUnconfirmedID && prior.kind === 'embedding_setup' ? prior : undefined } : reply;
      this.version += 1; if (releaseReviewForRead) this.releaseReviewRequested = false;
      this.error = this.cancelUnconfirmedID ? 'Cancellation is unconfirmed. Check the original operation.' : this.startUnconfirmedID ? 'Setup is unconfirmed. Check the original operation.' : '';
      this.publish(); return;
    }
    if (this.releaseReviewRequired && releaseReviewForRead && (reply.operation_error || ollamaSetupConfigurationError(reply) || !reply.setup_state || !Number.isSafeInteger(reply.config_revision) || reply.config_revision <= 0 ||
      typeof reply.endpoint !== 'string' || !reply.endpoint || typeof reply.setup_state.configured_model !== 'string' || !reply.setup_state.configured_model)) {
      this.releaseReviewRequested = false; this.publish(); return;
    }
    const pendingID = this.cancelUnconfirmedID ?? this.startUnconfirmedID; const op = reply.operation; const consent = this.startUnconfirmedConsent;
    const wrongStartTarget = this.startUnconfirmedID && consent && (op?.endpoint !== consent.expected_endpoint ||
      op?.model !== consent.expected_model || op?.config_revision !== consent.expected_config_revision);
    if (pendingID && (reply.operation_error || op?.operation_id !== pendingID || op.kind !== 'embedding_setup' || wrongStartTarget)) {
      this.error = this.cancelUnconfirmedID ? 'Cancellation is unconfirmed. The original operation could not be observed; check again.'
        : 'Setup is unconfirmed. The original operation could not be observed; check again.';
      this.publish();
      return;
    }
    if (reply.operation_error === 'operation_not_found' && !pendingID) { this.operationID = undefined; this.refresh = true; }
    if (this.releaseReviewRequired && releaseReviewForRead) { this.releaseReviewRequired = false; this.releaseReviewRequested = false; }
    this.reply = reply; this.version += 1;
    const operation = reply.operation;
    const changed = reply.operation?.kind === 'embedding_setup' && reply.operation.status === 'failed' &&
      reply.operation.cause === 'setup_changed' && reply.operation.operation_id !== this.reviewedSetupChange;
    this.error = this.cancelUnconfirmedID ? 'Cancellation is unconfirmed. Check again for the current outcome.' : this.startUnconfirmedID ? 'Setup is unconfirmed. Check again for the current outcome.' : this.releaseReviewRequired ? 'Check again and review the current setup before choosing another action.' : changed ? ollamaSetupCauseText('setup_changed') : '';
    if (reply.operation?.kind === 'embedding_setup') this.operationID = reply.operation.operation_id;
    const state = reply.setup_state;
    this.report({ level: reply.operation?.status === 'failed' ? 'warn' : 'info', event: 'ollama.setup_observed', surface: 'shell',
      operation_id: reply.operation?.operation_id, cause: reply.operation_error ? setupCause({ code: reply.operation_error }) : (reply.operation?.cause || state?.cause) ? setupCause({ code: reply.operation?.cause || state?.cause }) : undefined,
      fields: { revision: reply.config_revision, install: state?.install_state ?? 'absent', daemon: state?.daemon_state ?? 'absent', embedding: state?.embedding_state ?? 'absent', stage: reply.operation?.stage ?? '', status: reply.operation?.status ?? '' } });
    this.publish();
  }
  private failed(value: unknown): void {
    const cause = setupCause(value);
    const message = cause === 'ERR-SETUP-RECOVERY-OTHER-OPERATOR' ? 'Another operator must review an unresolved setup before another can start.'
      : cause === 'ERR-SETUP-RECOVERY-REQUIRED' ? 'An earlier setup outcome or cleanup needs review before another attempt.' : ollamaSetupCauseText(cause);
    this.error = this.cancelUnconfirmedID
      ? `Cancellation is unconfirmed. ${message}` : this.startUnconfirmedID
        ? `Setup is unconfirmed. ${message}` : this.releaseReviewRequired ? `Review the current setup before another action. ${message}` : message;
    this.report({ level: 'warn', event: 'ollama.setup_observation_failed', surface: 'shell', cause, operation_id: this.operationID });
    this.publish();
  }
  private async observe(): Promise<void> {
    if (!this.listeners.size || this.busy || this.scopeBlocked) return;
    const epoch = this.epoch; const generation = this.readyGeneration; const releaseReviewForRead = this.releaseReviewRequested; this.busy = true; this.refresh = false; this.publish();
    try {
      const reply = await this.client.readOllamaEmbeddingSetup(this.operationID);
      if (this.listeners.size && epoch === this.epoch && generation === this.readyGeneration) this.received(reply, releaseReviewForRead);
    } catch (cause) {
      if (this.listeners.size && epoch === this.epoch && generation === this.readyGeneration) {
        if (releaseReviewForRead) this.releaseReviewRequested = false;
        if (setupCause(cause) === 'operation_not_found' && !this.cancelUnconfirmedID && !this.startUnconfirmedID) { this.operationID = undefined; this.refresh = true; }
        this.failed(cause);
      }
    } finally { this.busy = false; if (this.listeners.size && (this.refresh || epoch !== this.epoch || generation !== this.readyGeneration)) void this.observe(); else this.publish(); }
  }
  async start(consent: OllamaSetupConsent): Promise<void> {
    if (this.scopeBlocked || !this.listeners.size || this.busy || this.cancelUnconfirmedID || this.startUnconfirmedID || this.snapshot().recoveryReviewRequired || ollamaSetupConfigurationError(this.reply) || ollamaSetupRunning(this.reply)) return;
    const current = this.reply;
    if (!current || ollamaSetupAction(current.setup_state) !== consent.setup_action ||
      current.config_revision !== consent.expected_config_revision || current.endpoint !== consent.expected_endpoint ||
      current.setup_state?.configured_model !== consent.expected_model) {
      this.error = 'Ollama setup changed. Check again and review the current action.';
      this.publish();
      return;
    }
    const scope = cleanupScope(this.client); const reservation = this.pending.reserve('start'); if (!reservation) { this.error = 'Too many unconfirmed setup requests are retained. Resolve earlier requests before another attempt.'; this.publish(); return; } this.otherReviewRequired ||= this.pending.otherPendingCount > 0; const { record, token } = reservation; let id: string; try { id = this.mint(); } catch { this.settlePending(record, 'start', token); this.error = 'Setup request identity could not be created. Check again.'; this.publish(); return; } record.operationID = id; record.startID = id; record.startConsent = consent; const epoch = this.epoch; const generation = this.readyGeneration; this.busy = true; this.publish();
    if (generation !== this.readyGeneration || epoch !== this.epoch || scope !== cleanupScope(this.client)) { if (this.pending.isCurrent(record, 'start', token)) { record.startID = undefined; record.startConsent = undefined; if (record.operationID === id) record.operationID = undefined; this.settlePending(record, 'start', token); } this.busy = false; this.error = 'The operator changed before setup was requested. Check setup again.'; this.refresh = true; if (this.listeners.size) void this.observe(); else this.publish(); return; } try {
      const reply = await this.client.startOllamaEmbeddingSetup(id, consent);
      // A durable queued admission may intentionally omit inventory. Refresh
      // it even if its state-change push arrived late or was lost.
      if (!reply.setup_state) this.refresh = true;
      if (reply.operation_error || reply.operation?.operation_id !== id || reply.operation.kind !== 'embedding_setup' ||
        reply.operation.endpoint !== consent.expected_endpoint || reply.operation.model !== consent.expected_model || reply.operation.config_revision !== consent.expected_config_revision) this.refresh = true;
      if (this.listeners.size && epoch === this.epoch && generation === this.readyGeneration && this.pending.isCurrent(record, 'start', token)) this.received(reply); else this.refresh = true;
    } catch (cause) {
      const owned = generation === this.readyGeneration && this.pending.isCurrent(record, 'start', token); if (owned && definiteStartRefusal(cause)) { record.startID = undefined; record.startConsent = undefined; record.operationID = undefined; this.settlePending(record, 'start', token); }
      else this.refresh = true;
      if (owned && this.listeners.size && epoch === this.epoch) this.failed(cause);
      else if (owned) this.error = this.startUnconfirmedID ? 'Setup is unconfirmed. Check again for the current outcome.' : ollamaSetupCauseText(setupCause(cause));
    }
    finally { this.busy = false; this.publish(); if (this.listeners.size) { void this.readJobs(); if (this.refresh || epoch !== this.epoch) void this.observe(); } }
    // A lost acknowledgement is observed by the exact caller command ID;
    // installer commands are never automatically repeated.
  }

  async cancel(): Promise<void> {
    const id = this.reply?.operation?.operation_id;
    if (this.scopeBlocked || this.jobsAction || this.pendingRecovery || !this.listeners.size || this.busy || this.cancelUnconfirmedID || !id || !ollamaSetupRunning(this.reply)) return;
    const scope = cleanupScope(this.client); const reservation = this.pending.reserve('cancel'); if (!reservation) { this.error = 'Too many unconfirmed setup requests are retained. Resolve earlier requests before another attempt.'; this.publish(); return; } this.otherReviewRequired ||= this.pending.otherPendingCount > 0; const { record, token } = reservation; let command: string; try { command = this.mint(); } catch { this.settlePending(record, 'cancel', token); this.error = 'Cancellation request identity could not be created. Check again.'; this.publish(); return; } const epoch = this.epoch; const generation = this.readyGeneration; record.cancelID = id; record.cancelCommandID = command; record.operationID = id; this.busy = true; this.publish();
    if (generation !== this.readyGeneration || epoch !== this.epoch || scope !== cleanupScope(this.client)) { if (this.pending.isCurrent(record, 'cancel', token)) { record.cancelID = undefined; record.cancelCommandID = undefined; this.settlePending(record, 'cancel', token); } this.busy = false; this.error = 'The operator changed before cancellation was requested. Check setup again.'; this.refresh = true; if (this.listeners.size) void this.observe(); else this.publish(); return; } try {
      const reply = await this.client.cancelOllamaEmbeddingSetup(id, command);
      if (!reply.setup_state) this.refresh = true;
      if (this.listeners.size && epoch === this.epoch && generation === this.readyGeneration && this.pending.isCurrent(record, 'cancel', token)) this.received(reply);
    }
    catch (cause) {
      this.refresh = true; if (generation === this.readyGeneration && this.pending.isCurrent(record, 'cancel', token)) { record.cancelID = id; record.operationID = id;
      if (this.listeners.size && epoch === this.epoch) this.failed(cause); else this.error = 'Cancellation is unconfirmed. Check again for the current outcome.'; }
    }
    finally { this.busy = false; this.refresh = true; this.publish(); if (this.listeners.size) { void this.readJobs(); void this.observe(); } }
  }
}
