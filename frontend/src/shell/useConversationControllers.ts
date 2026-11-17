import { useCallback, useMemo, useRef, useState } from 'react';
import { pageHostClient, type Accepted, type HostReady } from '../bridge/client';
import type { ConversationCatalogEntry, StandingRoute } from '../bridge/generated/conversation.gen';
import type { StandingAgentDefinition } from '../bridge/configClient';
import type { BrowserViewState } from '../browser/browserControl';
import { sameAttachment } from './conversationControllerState';
import { useConversationJournal } from './useConversationJournal';
import { useConversationMessaging } from './useConversationMessaging';
import { typedErrorOf } from './transcriptModel';
import { useComposerImages } from './useComposerImages';
import { useChatModelCatalog } from './useChatModelCatalog';
import { selectAgentRoute } from './agentRouteSelection';
import type { BrowserAnswerPrimePreparation } from '../bridge/generated/browserAnswerPrime.gen';
import { useGlobalWorkObservation } from './useGlobalWorkObservation';
import { applyAcknowledgedTarget, applyPresentationUpdates } from './conversationPresentation';
import { useConversationModelChoiceMutations } from './useConversationModelChoiceMutations';
import { useConversationRename } from './useConversationRename';
import { useConversationArchive } from './useConversationArchive';
import { activeReadyFor, tabsFor } from './conversationViewProjection';
import { useConversationWindowTabs } from './useConversationWindowTabs';
import { useBackgroundTabSignals } from './useBackgroundTabSignals';
import type { TranscriptBranchRequest } from './TranscriptMessageActions';
import { branchNoticeText } from './branchNotice';
import { branchTitle } from './branchEmptyMessage';
import { useHostConnection, type HostViewRecovery } from './useHostConnection';
import type { RecoveryContext } from '../bridge/reconnectController';
export type { ConversationController } from './conversationControllerState';
export interface UseConversationControllersOptions { readonly managedRecovery?: boolean; readonly recoveryViews?: HostViewRecovery; readonly announce?: (level: 'polite' | 'assertive', text: string, clearIfCurrent?: string) => void; readonly browser?: BrowserViewState; }
export function useConversationControllers(options: UseConversationControllersOptions = {}) {
  const announceRef = useRef(options.announce); announceRef.current = options.announce;
  const announceTabs = useCallback((text: string) => announceRef.current?.('assertive', text), []);
  const client = useMemo(() => pageHostClient(), []);
  const [ready, setReady] = useState<HostReady | null>(null);
  const readyRef = useRef<HostReady | null>(null);
  const managedRecovery = useRef(options.managedRecovery === true).current;
  if (managedRecovery !== (options.managedRecovery === true)) throw new Error('Recovery mode must remain stable.');
  if (!managedRecovery) readyRef.current = ready;
  const modelCatalog = useChatModelCatalog(client, ready, setReady);
  const [route, setRoute] = useState<StandingRoute | null>(null);
  const [catalog, setCatalog] = useState<readonly ConversationCatalogEntry[]>([]);
  const refreshGeneration = useRef(0);
  const recoveryContext = useRef<RecoveryContext>();
  const preferenceTail = useRef<Promise<void>>(Promise.resolve());
  const refreshRef = useRef<() => Promise<ConversationCatalogEntry[]>>(async () => []);
  const onCommittedHeadAdvanced = useCallback((conversationId: string, _headId: string, _generation: number) => {
    if (managedRecovery) return;
    void refreshRef.current().catch((error) =>
      console.warn('conversation.catalog.refresh.failed', typedErrorOf(error)?.code ?? 'unavailable', conversationId, 'effect: conversation list may be stale'));
  }, []);
  const journal = useConversationJournal(client, onCommittedHeadAdvanced, managedRecovery);
  const { controllers, current, write, mutate, hydrate } = journal;
  const globalCounts = useGlobalWorkObservation(client, ready, controllers, write);
  const refresh = useCallback(async (context?: RecoveryContext) => {
    context ??= recoveryContext.current;
    const capturedReady = readyRef.current;
    const generation = ++refreshGeneration.current;
    const rows: ConversationCatalogEntry[] = []; let cursor: string | undefined;
    do {
      const page = await client.conversationCatalog({ limit: 100, cursor });
      if (managedRecovery && capturedReady !== readyRef.current) throw new Error('Catalog connection changed.');
      if (context && (context.signal.aborted || !context.isCurrent())) throw new Error('Catalog recovery expired.');
      rows.push(...page.conversations); cursor = page.next_cursor ?? undefined;
      if (cursor === undefined) {
        if (generation !== refreshGeneration.current) { if (context) throw new Error('Catalog read superseded.'); return []; }
        setCatalog(rows); setRoute(page.standing_route);
        write((items) => Object.fromEntries(Object.entries(items).map(([id, item]) => {
          const row = rows.find((entry) => entry.conversation_id === id);
          return [id, row === undefined ? item : { ...item, title: row.title || `Conversation ${id.slice(0, 8)}` }];
        })));
      }
    } while (cursor !== undefined);
    return rows;
  }, [client, write]);
  refreshRef.current = refresh;
  const tabs = useConversationWindowTabs({ client, readyRef, setReady, current, write, mutate, hydrate,
    refresh, announce: announceTabs, managedRecovery, hydrateGuarded: managedRecovery ? journal.hydrateGuarded : undefined });
  const { captureTabGuard } = tabs;
  const connection = useHostConnection({ client, views: options.recoveryViews,
    installReady: value => { readyRef.current = value; setReady(value); },
    finishRecovery: journal.finishRecovery,
    prepareRecovery: context => { recoveryContext.current = context; journal.prepareRecovery(context); }, recoverTabs: tabs.recoverTabs, refreshCatalog: refresh,
    drainJournal: () => journal.drainRecovery(tabs.captureTabGuard()) });
  const { activeId, activeID, select } = tabs;
  useBackgroundTabSignals(client, controllers, activeId, mutate, options.announce);
  const rename = useConversationRename(client, refresh);
  const transitioning = useRef(new Set<string>());
  const onAcceptedInput = useCallback(() => {
    void refreshRef.current().catch((error) =>
      console.warn('conversation.catalog.refresh.failed', typedErrorOf(error)?.code ?? 'unavailable', 'effect: conversation list may be stale'));
  }, []);
  const { operations, inbox, permissionTier, defaultPermissionTier } = useConversationMessaging(client, journal, activeID, ready, options.announce, undefined, onAcceptedInput, transitioning);
  const beginLeave = useCallback((id: string) => {
    if (transitioning.current.has(id)) throw new Error('A conversation action is already in progress.');
    const controller = current.current[id];
    if (controller?.draft || controller?.images.length || inbox.hasLocal(id))
      throw new Error('This conversation has an unsent or unconfirmed message or attachment. Open it and resolve that work before archiving or deleting.');
    transitioning.current.add(id);
    return () => { transitioning.current.delete(id); };
  }, [current, inbox]);
  const archive = useConversationArchive(client, refresh, tabs.forgetTab, useCallback((id: string) => current.current[id] !== undefined, [current]), beginLeave);
  const images = useComposerImages(client, journal, activeID, ready, options.browser ?? {
    attached: false, target_id: null, generation: null, loading: false, can_go_back: false, can_go_forward: false,
    observation: null, navigation: null, input_owner: { revision: 0, state: 'unavailable', auto_acquire: false, owner: null, previous_owner: null, resumable: false, expires_at: null, cause: '', effect_unobserved: false, latch_durability: 'unknown', latch_durability_revision: 0 },
    tabs: [], active_tab_id: '', history: [], history_status: null, history_error: '', bookmarks: [], answers: [],
  }, options.announce);
  const openMutation = tabs.openMutation;
  const create = useCallback(async (title?: string): Promise<string | undefined> => {
    if (route === null) return undefined;
    const guard = captureTabGuard(); guard.check();
    const mutation = await client.conversationNew({ standing_route_id: route.standing_route_id,
      ...(title === undefined ? {} : { title }) });
    guard.check(); setRoute(mutation.standing_route); await openMutation(mutation, title ?? 'New conversation', true, guard); await refresh();
    return mutation.conversation.conversation_id;
  }, [captureTabGuard, client, openMutation, refresh, route]);
  // The model picker's callback is memoized; it reaches the current create through this ref, not a stale one.
  const createRef = useRef(create); createRef.current = create;
  const createForAgent = useCallback(async (definition: StandingAgentDefinition, commandId?: string) => {
    const guard = captureTabGuard(); guard.check();
    const mutation = await client.agentConversationNew({ standing_agent_id: definition.standing_agent_id,
      command_id: commandId });
    await openMutation(mutation, definition.display_name, true, guard);
    await refresh();
  }, [captureTabGuard, client, openMutation, refresh]);
  const resume = useCallback(async (id: string, activate?: () => boolean) => {
    const origin = activeID.current;
    const originAttachment = origin === null ? null : current.current[origin]?.attachment ?? null;
    const mayActivate = activate === undefined ? true : () => activeID.current === origin
      && origin !== null && sameAttachment(current.current[origin]?.attachment ?? null, originAttachment) && activate();
    const guard = captureTabGuard(); guard.check();
    const mutation = await client.conversationResume({ conversation_id: id });
    await openMutation(mutation, catalog.find((row) => row.conversation_id === id)?.title || 'Conversation', mayActivate, guard);
    try {
      await refresh();
    } catch (error) {
      console.warn('conversation.catalog.refresh.failed', typedErrorOf(error)?.code ?? 'unavailable', 'effect: conversation list may be stale');
      announceRef.current?.('assertive', 'The conversation opened, but the saved conversation list could not be refreshed.');
    }
  }, [captureTabGuard, activeID, catalog, client, current, openMutation, refresh]);
  const promote = useCallback(async (id = activeID.current ?? '') => {
    const coordinate = current.current[id]?.coordinate ?? catalog.find((row) => row.conversation_id === id);
    if (coordinate === undefined) return;
    if (coordinate.standing_agent_id !== 'agent:prime:main') {
      const guard = captureTabGuard(); guard.check();
      await selectAgentRoute(client, coordinate); guard.check();
      await refresh();
      return;
    }
    if (route === null) return;
    const guard = captureTabGuard(); guard.check();
    const mutation = await client.conversationPromote({ standing_route_id: route.standing_route_id,
      expected_route_revision: route.route_revision, conversation_id: coordinate.conversation_id,
      expected_head_id: coordinate.head_id, expected_conversation_generation: coordinate.generation });
    guard.check(); setRoute(mutation.standing_route); await refresh();
  }, [captureTabGuard, catalog, client, current, refresh, route]);
  const duplicate = useCallback(async (id: string) => {
    const source = current.current[id];
    if (source?.attachment == null) return;
    const guard = captureTabGuard(); guard.check();
    const mutation = await client.conversationDuplicate({ attachment_id: source.attachment.attachment_id,
      conversation_id: source.coordinate.conversation_id,
      expected_head_id: source.coordinate.head_id, expected_conversation_generation: source.coordinate.generation,
      title: branchTitle(source.title) });
    await openMutation(mutation, mutation.conversation.conversation_id === id ? source.title : branchTitle(source.title), true, guard);
    await refresh();
  }, [captureTabGuard, client, current, openMutation, refresh]);
  const branch = useCallback(async (id: string, request: TranscriptBranchRequest) => {
    const source = current.current[id];
    if (source?.attachment == null) return;
    const { throughGeneration, draft, omitted } = request;
    const title = `Branch of ${source.title.replace(/ Ãƒâ€šÃ‚Â· Main$/, '')}`;
    const guard = captureTabGuard(); guard.check();
    const mutation = await client.conversationBranch({ attachment_id: source.attachment.attachment_id,
      conversation_id: source.coordinate.conversation_id,
      expected_head_id: source.coordinate.head_id, expected_conversation_generation: source.coordinate.generation,
      through_generation: throughGeneration, title, omitted_parts: omitted ? omitted.images + omitted.other : 0 });
    await openMutation(mutation, title, true, guard); guard.check();
    // The receipt's notice stays in the new tab until dismissed. Edit and
    // resend: the old text waits in the composer; nothing is sent until the
    // operator sends it.
    const branchNotice = branchNoticeText(title, throughGeneration, mutation.branch, omitted, draft !== undefined);
    mutate(mutation.conversation.conversation_id, (item) => ({ ...item, branchNotice, ...(draft === undefined || item.draft !== '' ? {} : { draft }) }));
    announceRef.current?.('polite', branchNotice);
    await refresh();
  }, [captureTabGuard, client, current, mutate, openMutation, refresh]);
  const dismissBranchNotice = useCallback(() => { if (activeID.current !== null) mutate(activeID.current, (item) => ({ ...item, branchNotice: null })); }, [mutate]);
  const setTabPreference = useCallback(async (id: string, field: 'muted', desired?: boolean) => {
    const prior = preferenceTail.current;
    const run = prior.catch(() => undefined).then(async () => {
      const source = current.current[id];
      if (source?.attachment == null) throw new Error('Conversation is detached; open it in Chat before changing its stream state.');
      const attachment = source.attachment;
      const value = desired ?? !source[field];
      const guard = captureTabGuard(); guard.check();
      const mutation = await client.conversationTabPreference({ attachment_id: attachment.attachment_id, conversation_id: source.coordinate.conversation_id, expected_presentation_revision: source.presentationRevision, [field]: value });
      guard.check();
      if (!Number.isSafeInteger(mutation.presentation_revision) || (mutation.presentation_revision ?? 0) <= 0 || typeof mutation.muted !== 'boolean' || mutation.muted !== value) throw new Error('Conversation stream state acknowledgement was incomplete. Refresh the saved state.');
      if (mutation.conversation.conversation_id !== id || !sameAttachment(mutation.attachment ?? null, attachment) || !sameAttachment(current.current[id]?.attachment ?? null, attachment)) throw new Error('Conversation attachment changed. Refresh the saved state.');
      write((items) => ({ ...applyPresentationUpdates(items, mutation.presentation_updates), [id]: applyAcknowledgedTarget(items[id], mutation, attachment.attachment_id, attachment.attachment_revision) }));
    });
    preferenceTail.current = run.catch(() => undefined);
    await run;
  }, [captureTabGuard, client, current, mutate, write]);
  const setDraft = useCallback((draft: string) => { if (activeID.current !== null) mutate(activeID.current, (item) => ({ ...item, draft })); }, [mutate]);
  // A conversation shown outside Chat (a Board pane) edits the same saved draft its tab shows.
  const setDraftFor = useCallback((id: string, draft: string) => mutate(id, (item) => ({ ...item, draft })), [mutate]);
  const appendDraft = useCallback((text: string): boolean => {
    const id = activeID.current;
    if (id === null || !current.current[id]) return false;
    mutate(id, (item) => ({ ...item, draft: [item.draft, text].filter(Boolean).join('\n') }));
    return true;
  }, [activeID, current, mutate]);
  const { selectRouteModel, setConversationEffort, setConversationWindow } = useConversationModelChoiceMutations(client, current, activeID, mutate, announceRef, () => createRef.current());
  const refreshTranscript = useCallback(async (requestedID?: string) => {
    const refreshID = requestedID ?? activeID.current;
    if (refreshID !== null && refreshID !== undefined) { const id = refreshID;
      const guard = captureTabGuard(); guard.check();
      const mutation = await client.conversationResume({ conversation_id: id }); await openMutation(mutation, current.current[id]?.title || 'Conversation', false, guard); }
    await refresh();
  }, [captureTabGuard, client, current, openMutation, refresh]);
  const active = activeId === null ? null : controllers[activeId] ?? null;
  const bindings = ready?.bindings ?? [];
  const activeReady = activeReadyFor(ready, active);
  const activeOperations = active?.operations ?? [];
  const workspaceTarget = useCallback((id: string) => {
    const item = current.current[id];
    return item?.attachment ? { title: item.title, attachment: item.attachment } : null;
  }, [current]);
  const loadBrowserConversation = useCallback(async (id: string) => {
    if (readyRef.current === null) throw new Error('Host is not ready to load this conversation.');
    const item = current.current[id];
    if (item?.attachment !== null && item?.attachment !== undefined) {
      if (managedRecovery) await journal.hydrateGuarded(id, captureTabGuard()); else await hydrate(id);
      return;
    }
    const row = catalog.find((candidate) => candidate.conversation_id === id);
    const guard = captureTabGuard(); guard.check();
    const mutation = await client.conversationResume({ conversation_id: id });
    if (mutation.attachment == null) throw new Error('Conversation resume returned no attachment.');
    await openMutation(mutation, row?.title || `Conversation ${id.slice(0, 8)}`, false, guard);
  }, [captureTabGuard, catalog, client, current, hydrate, openMutation]);
  const sendPreparedBrowserAnswer = useCallback(async (preparation: BrowserAnswerPrimePreparation): Promise<Accepted> => {
    const targetID = preparation.target.target.conversation_id;
    await loadBrowserConversation(targetID);
    return operations.sendBrowserAnswer(preparation);
  }, [loadBrowserConversation, operations.sendBrowserAnswer]);
  const counts = globalCounts.counts;
  return { refreshViews: connection.refreshViews, desiredTabs: tabs.desiredTabs, captureTabGuard, journal, client, ready, activeReady, bindings, catalog, route, workspaceTarget, ...modelCatalog,
    browserConversations: Object.values(controllers).map((item) => ({ conversationId: item.id,
      standingAgentId: item.coordinate.standing_agent_id, title: item.title, operations: item.operations,
      messages: item.messages, hydrated: item.hydrated })),
    loadBrowserConversation,
    tabs: tabsFor(controllers, catalog, tabs.tabOrder, activeId), tabOrder: tabs.tabOrder, tabsSettled: tabs.settled, conversations: controllers,
    active, activeId, select, setDraft, setDraftFor, appendDraft, send: inbox.send, inbox, sendBrowserAsk: operations.sendBrowserAsk, sendPreparedBrowserAnswer,
    recoverableDrafts: Object.values(controllers).filter((item) => (item.id !== activeId || !item.attachment) && (item.draft || item.images.length > 0)),
    reconcileBrowserAnswerPrime: operations.reconcileBrowserAnswerPrime, cancel: operations.cancel,
    create, createForAgent, resume, promote, detach: tabs.closeTab, closeTab: tabs.closeTab,
    duplicate, branch, dismissBranchNotice, rename, archive, unavailableTabs: tabs.unavailableTabs, windowStateError: tabs.stateError,
    retryWindowState: tabs.retryRestore, retrySavedTab: tabs.retrySavedTab,
    mute: (id = activeID.current ?? '') => setTabPreference(id, 'muted'), refresh, hostState: client.hostState(),
    conversationCount: catalog.length || Object.keys(controllers).length,
    modelLabel: active?.selectedRouteModel?.vendor_model_id ?? (client.hostState() === 'no-host' ? 'No host' : 'Choose model'),
    messages: active?.messages ?? [], images: active?.images ?? [], imageImportAvailable: ready?.image_import_available === true,
    captureImageChooser: images.captureChooser, addImageFiles: images.addFiles, removeImage: images.remove, retryImage: images.retry,
    selectedRouteModel: active?.selectedRouteModel ?? null, permissionTier, defaultPermissionTier,
    modelChoiceSource: active?.modelChoiceSource ?? 'none', modelChoiceEffort: active?.modelChoiceEffort ?? '',
    modelChoiceEffortOverride: active?.modelChoiceEffortOverride ?? '',
    modelChoiceEffortSource: active?.modelChoiceEffortSource ?? 'admin',
    modelChoiceInheritedEffort: active?.modelChoiceInheritedEffort ?? '',
    modelChoiceInheritedSource: active?.modelChoiceInheritedSource ?? 'admin',
    modelChoiceRevision: active?.modelChoiceRevision ?? 0, modelChoiceWindow: active?.modelChoiceWindow ?? '', selectRouteModel, setConversationEffort, setConversationWindow,
    operations: activeOperations, counts, workStatusError: globalCounts.error, retryWorkStatus: globalCounts.retry, refreshTranscript };
}
