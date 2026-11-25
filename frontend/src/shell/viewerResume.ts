import type { HostClient } from '../bridge/client';
import type { ConversationAttachment } from '../bridge/generated/conversation.gen';
import type { RecoveryContext } from '../bridge/reconnectController';
import type { ImageChooserCapture } from './composerTypes';
import type { ConversationController } from './conversationControllerState';
import type { TabEffectGuard } from './conversationTabRecovery';
import { noteOpenTiming } from './conversationOpenTimings';

/**
 * A reconnect to the same running host does not need the whole transcript again. The page already holds every
 * frame up to its scan cursor, and the host's frame sequence only restarts when the host process does
 * (host_incarnation). So when the host is the same, the page still holds a hydrated conversation, and the
 * conversation's head is the one the page has, the new attachment is swapped in and only the frames after the
 * cursor are read. Anything else is a full attach, and the cause is logged (viewer.resume).
 */
export type ResumeCause = 'same_incarnation_cursor_ok' | 'incarnation_changed' | 'head_changed' | 'not_hydrated';
export type ResumeDecision = Readonly<{ resume: boolean; cause: ResumeCause; cursor: number }>;
type Standing = Readonly<{ conversation_id: string; head_id: string; generation: number }>;
type Parts = Readonly<{ frames?: boolean; choice?: boolean; notices?: boolean }>;

export function decideResume(item: ConversationController | undefined, standing: Standing,
  attachment: ConversationAttachment | null | undefined, context: RecoveryContext): ResumeDecision {
  const cursor = item?.scannedSequence ?? 0;
  const decide = (resume: boolean, cause: ResumeCause): ResumeDecision => ({ resume, cause, cursor });
  if (item === undefined || item.attachment === null || !attachment || attachment.closed) return decide(false, 'not_hydrated');
  if (context.previousHostIncarnation !== undefined && context.previousHostIncarnation !== context.hostIncarnation) {
    return decide(false, 'incarnation_changed');
  }
  if (context.previousHostIncarnation === undefined || !item.hydrated || item.stale !== null) return decide(false, 'not_hydrated');
  const head = item.coordinate;
  if (head.conversation_id !== standing.conversation_id || head.head_id !== standing.head_id
    || head.generation !== standing.generation) return decide(false, 'head_changed');
  return decide(true, 'same_incarnation_cursor_ok');
}

/** The one place a controller takes a new attachment while keeping what it has read: transcript, frames, cursor, draft. */
export function swapAttachment(item: ConversationController, attachment: ConversationAttachment): ConversationController {
  return { ...item, attachment };
}

/** A composer upload belongs to one attachment. Binding it to the controller's current one (retry after a
 * reconnect swapped it) is the same rule for a retry and for a resumed viewer. */
export function rebindCapture(capture: ImageChooserCapture, item: ConversationController & { attachment: ConversationAttachment },
  draftId: string): ImageChooserCapture {
  return { ...capture, conversation_id: item.coordinate.conversation_id, standing_agent_id: item.coordinate.standing_agent_id,
    head_id: item.coordinate.head_id, generation: item.coordinate.generation, attachment_id: item.attachment.attachment_id,
    attachment_revision: item.attachment.attachment_revision, draft_id: draftId };
}

/** Resolves after the browser has had a chance to paint, or after maxMs when it never paints (a background tab). */
export function afterPaint(maxMs = 250): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, maxMs);
    if (typeof requestAnimationFrame !== 'function') return;
    requestAnimationFrame(() => requestAnimationFrame(() => { clearTimeout(timer); resolve(); }));
  });
}

type AttachDeps = Readonly<{
  client: Pick<HostClient, 'lastReady'>;
  hydrate(id: string, guard: TabEffectGuard): Promise<void>;
  readFrames(id: string, isLive: () => boolean, guard: TabEffectGuard): Promise<void>;
  /** Records parts to read once recovery has painted the chat; runs nothing itself while recovery is busy. */
  defer(id: string, parts: Parts): Promise<void>;
}>;
export type RecoveryAttach = (id: string, guard: TabEffectGuard, resume: boolean) => Promise<void>;

/**
 * What a managed reconnect reads before the chat can paint: the transcript (full attach) or nothing (resume), then
 * the frames after the cursor. Model choice and notices are not on that path; they run with the catalog, the
 * window state and the views once the chat has painted.
 */
export function createRecoveryAttach(deps: AttachDeps): RecoveryAttach {
  return async (id, guard, resume) => {
    if (!resume) { await deps.hydrate(id, guard); guard.check(); }
    if (deps.client.lastReady()?.chat_only === true) { void deps.defer(id, { frames: true, choice: true, notices: true }); return; }
    const began = performance.now();
    await deps.readFrames(id, () => guard.isCurrent(), guard); guard.check();
    void deps.defer(id, { choice: true, notices: true });
    noteOpenTiming(id, 'ms_parts', performance.now() - began);
  };
}
