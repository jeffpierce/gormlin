import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationFrame } from '../bridge/generated/conversation.gen';
import { typedErrorOf } from './transcriptModel';
import { hydrateController, mergeControllerFrames, sameAttachment, sameModelChoiceObservation, observedModelChoice, type ConversationController } from './conversationControllerState';
import { mergeNoticeHistory, noticeFromRow } from './conversationNotices';
import { scopeOf } from './conversationControllerState';
import { ConversationPollScheduler } from './conversationPollScheduler';
import { ConversationPollCadence } from './conversationPollCadence';

const ANCILLARY_IDLE_MS = 15_000;

const observationOf = (item: ConversationController | undefined): string => item === undefined ? '' :
  [item.scannedSequence, item.throughSequence, item.coordinate.generation, item.notices.length, item.modelChoiceRevision,
    item.attachment?.attachment_revision].join('|');

/**
 * A failed or expired background read (a typed host failure such as reply-timeout) keeps the last observed
 * conversation and shows nothing; the bridge already logged the cause. Only a host reply that violates the wire
 * contract is a fault the operator must see.
 */
function journalContractFault(error: unknown): string | null {
  if (typedErrorOf(error) || !(error instanceof Error)) return null;
  const message = error.message.replace(/\s+/g, ' ').trim();
  return /^(?:The host returned (?:an incomplete|malformed) [a-z0-9 .-]+|Saved frame replay returned an invalid scan cursor)\.$/i.test(message)
    ? message.slice(0, 240) : null;
}

export function useConversationJournal(client: HostClient,
  onCommittedHeadAdvanced?: (conversationId: string, headId: string, generation: number) => void) {
  const [controllers, setControllers] = useState<Record<string, ConversationController>>({});
  const current = useRef<Record<string, ConversationController>>({});
  const epochs = useRef(new Map<string, number>());
  const polling = useRef(new Set<string>());
  const pollScheduler = useRef<ConversationPollScheduler | null>(null);
  if (pollScheduler.current === null) pollScheduler.current = new ConversationPollScheduler(2);
  const selectedConversation = useRef<string | null>(null);
  const hydrating = useRef(new Set<string>());
  const alive = useRef(true);
  const pollGeneration = useRef(0);
  const cadence = useRef(new ConversationPollCadence());
  const retainedNotices = useRef(new Set<string>());
  const ancillaryAt = useRef(new Map<string, number>());
  const write = useCallback((update: (items: Record<string, ConversationController>) => Record<string, ConversationController>) => {
    if (!alive.current) return;
    const next = update(current.current);
    current.current = next;
    setControllers(next);
  }, []);
  const mutate = useCallback((id: string, update: (item: ConversationController) => ConversationController) => {
    write((items) => items[id] === undefined ? items : { ...items, [id]: update(items[id]) });
  }, [write]);
  const ingest = useCallback((id: string, frames: readonly ConversationFrame[]) => {
    const advanced: { coordinate: ConversationController['coordinate'] | null } = { coordinate: null };
    mutate(id, (item) => {
      const next = mergeControllerFrames(item, frames);
      if (next.coordinate.generation > item.coordinate.generation) advanced.coordinate = next.coordinate;
      return next;
    });
    if (advanced.coordinate) onCommittedHeadAdvanced?.(id, advanced.coordinate.head_id, advanced.coordinate.generation);
  }, [mutate, onCommittedHeadAdvanced]);
  const acknowledge = useCallback(async (id: string) => {
    if (!alive.current) return;
    const item = current.current[id]; const a = item?.attachment;
    if (!item?.hydrated || a == null || item.throughSequence <= a.acknowledged_sequence) return;
    const through = item.throughSequence;
    await client.conversationAck({ attachment_id: a.attachment_id, attachment_revision: a.attachment_revision,
      conversation_id: id, through_sequence: through });
    mutate(id, (latest) => !sameAttachment(latest.attachment, a) ? latest : { ...latest,
      attachment: { ...a, acknowledged_sequence: Math.max(latest.attachment!.acknowledged_sequence, through) } });
  }, [client, mutate]);
  const hydrate = useCallback(async (id: string) => {
    const before = current.current[id]; const a = before?.attachment;
    if (!alive.current || a == null || hydrating.current.has(id)) return;
    hydrating.current.add(id);
    const epoch = (epochs.current.get(id) ?? 0) + 1; epochs.current.set(id, epoch);
    try {
      const reply = await client.conversationHydrate({ conversation_id: id,
        attachment_id: a.attachment_id, attachment_revision: a.attachment_revision });
      if (!alive.current || epochs.current.get(id) !== epoch) return;
      let invalidChoiceProjection = false;
      const advanced: { coordinate: ConversationController['coordinate'] | null } = { coordinate: null };
      mutate(id, (item) => {
        if (!sameAttachment(item.attachment, a)) return item;
        const hydrated = hydrateController(item, reply, sameModelChoiceObservation(item, before));
        if (hydrated.coordinate.generation > item.coordinate.generation) advanced.coordinate = hydrated.coordinate;
        invalidChoiceProjection = hydrated.modelChoiceProjectionInvalid;
        return hydrated;
      });
      if (advanced.coordinate) onCommittedHeadAdvanced?.(id, advanced.coordinate.head_id, advanced.coordinate.generation);
      if (invalidChoiceProjection) void client.uiEvent({ level: 'warn', event: 'conversation.hydration.model_choice_invalid',
        surface: 'chat', conversation_id: id, cause: 'schema_invalid' }).catch(() => undefined);
      await acknowledge(id);
    } catch (error) {
      const fault = journalContractFault(error);
      if (fault && epochs.current.get(id) === epoch) mutate(id, (item) => ({ ...item, stale: fault }));
    } finally { hydrating.current.delete(id); }
  }, [acknowledge, client, mutate, onCommittedHeadAdvanced]);
  const refreshChoice = useCallback(async (id: string) => {
    const before = current.current[id]; const a = before?.attachment;
    if (!alive.current || !before?.hydrated || a == null) return;
    try {
      const choice = await client.conversationModelChoiceRead({ conversation_id: id,
        attachment_id: a.attachment_id });
      mutate(id, (item) => sameAttachment(item.attachment, a) && sameModelChoiceObservation(item, before)
        ? observedModelChoice(item, choice) : item);
    } catch (error) {
      const cause = typedErrorOf(error)?.code ?? 'unavailable';
      if (alive.current) void client.uiEvent({ level: cause === 'reply-timeout' ? 'info' : 'warn', event: 'conversation.model_choice.read_failed',
        surface: 'chat', conversation_id: id, cause }).catch(() => undefined);
    }
  }, [client, mutate]);
  const pollSweep = useCallback(async (id: string, generation: number) => {
    const isLive = () => alive.current && pollGeneration.current === generation;
    if (!isLive() || polling.current.has(id)) return;
    polling.current.add(id);
    let moved = false;
    try {
      for (let pageNumber = 0; pageNumber < 10; pageNumber += 1) {
        const before = current.current[id]; const a = before?.attachment;
        if (a == null) return;
        if (!before.hydrated) { await hydrate(id); return; }
        const page = await client.conversationFrames({ conversation_id: id,
          attachment_id: a.attachment_id, attachment_revision: a.attachment_revision,
          after_sequence: before.scannedSequence, limit: 100 });
        if (!isLive() || !sameAttachment(current.current[id]?.attachment ?? null, a)) return;
        if (!Number.isSafeInteger(page.through_sequence) || page.through_sequence < before.scannedSequence
          || page.has_more && page.through_sequence === before.scannedSequence
          || page.frames.some((frame) => !Number.isSafeInteger(frame.conversation_sequence)
            || frame.conversation_sequence <= before.scannedSequence || frame.conversation_sequence > page.through_sequence)) {
          throw new Error('Saved frame replay returned an invalid scan cursor.');
        }
        if (page.frames.length > 0 || page.through_sequence > before.scannedSequence) moved = true;
        // Merge into the latest state. A live frame or hydration may have
        // arrived while the page request was in flight.
        ingest(id, page.frames);
        mutate(id, (latest) => sameAttachment(latest.attachment, a) ? mergeControllerFrames({ ...latest,
          scannedSequence: Math.max(latest.scannedSequence, page.through_sequence) }, []) : latest);
        await acknowledge(id);
        if (!isLive()) return;
        if (!page.has_more) break;
      }
      // Frames are the change signal. The model choice and notice list are re-read when frames moved, on the
      // first sweep after hydration, and otherwise at most every ANCILLARY_IDLE_MS, so an idle sweep is one read.
      const now = Date.now();
      if (!moved && now - (ancillaryAt.current.get(id) ?? 0) < ANCILLARY_IDLE_MS) return;
      ancillaryAt.current.set(id, now);
      await refreshChoice(id);
      if (!isLive()) return;
      const item = current.current[id]; const scope = item && scopeOf(item);
      if (scope) {
        // Upgrade old local stacks as well as new notices. Stable event IDs
        // make reconnect/retry idempotent and preserve occurrence history.
        for (const row of item.notices) {
          if (!isLive()) return;
          const notice = noticeFromRow(item, row); if (!notice) continue;
          for (const occurrence of notice.occurrences) if (!retainedNotices.current.has(occurrence.event_id)) {
            await client.conversationNoticeRecord(scope, notice, occurrence.event_id);
            if (!isLive()) return;
            retainedNotices.current.add(occurrence.event_id);
          }
        }
        const notices = await client.conversationNoticeList(scope);
        if (!isLive()) return;
        mutate(id, (latest) => mergeControllerFrames({ ...latest, notices: mergeNoticeHistory(latest, notices) }, []));
      }
    } catch (error) {
      const fault = journalContractFault(error);
      if (fault && isLive()) mutate(id, (item) => ({ ...item, stale: fault }));
    } finally { polling.current.delete(id); }
  }, [acknowledge, client, hydrate, ingest, mutate, refreshChoice]);
  const poll = useCallback((id: string) => {
    if (!alive.current || current.current[id]?.attachment == null) return Promise.resolve();
    const generation = pollGeneration.current;
    // An explicit poll means something just happened: the conversation is active again, so its idle backoff restarts.
    cadence.current.record(id, true, Date.now());
    return pollScheduler.current!.schedule(id, selectedConversation.current, () => pollSweep(id, generation));
  }, [pollSweep]);
  useEffect(() => {
    alive.current = true;
    const generation = ++pollGeneration.current;
    const tick = () => {
      if (!alive.current) return;
      const attached = Object.keys(current.current).filter((id) => current.current[id]?.attachment != null);
      cadence.current.retain(new Set(attached));
      const selected = selectedConversation.current, now = Date.now();
      const ids = attached.filter((id) => cadence.current.due(id, id === selected, now));
      pollScheduler.current!.scheduleBatch(ids, selected, async (id) => {
        const before = observationOf(current.current[id]);
        await pollSweep(id, generation);
        cadence.current.record(id, observationOf(current.current[id]) !== before, Date.now());
      });
    };
    pollScheduler.current!.resume();
    const timer = window.setInterval(tick, 1500);
    tick();
    return () => { alive.current = false; pollGeneration.current++; window.clearInterval(timer); pollScheduler.current!.pause(); };
  }, [pollSweep]);
  return { controllers, current, write, mutate, ingest, hydrate, poll, selectedConversation };
}

export type ConversationJournal = ReturnType<typeof useConversationJournal>;
