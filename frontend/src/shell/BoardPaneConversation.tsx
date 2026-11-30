import { useMemo, type ReactNode } from 'react';
import { Transcript, type TranscriptToolCallContext, type TranscriptToolCallSegment } from './Transcript';
import { TranscriptViewport } from './TranscriptViewport';
import type { OlderTranscriptHistory } from './TranscriptOlderHistory';
import { Composer } from './Composer';
import { RunInBackgroundButton, RunInBackgroundNote } from './RunInBackground';
import { PendingInbox, type InboxComposerControl } from './PendingInbox';
import { representedInboxIDs } from './transcriptPresentation';
import { transcriptRevision } from './layoutTranscriptPresentation';
import { useDisplayDefaults } from './displayDefaults';
import type { ShellMessage, ShellToolCall } from './transcriptModel';
import type { ComposerImage } from './composerTypes';
import type { RouteModelChoice } from './routeModelChoice';
import type { WaitingReply } from './conversationWaitingReply';
import './BoardPaneConversation.css';

/** What a Board pane shows of one open conversation: the same transcript, draft and queue Chat shows for it. */
export interface BoardPaneConversationView {
  readonly id: string;
  readonly title: string;
  /** Shown in place of the transcript and composer while the conversation is not open and read. */
  readonly note: string | null;
  readonly messages: readonly ShellMessage[];
  readonly draft: string;
  readonly draftStore: NonNullable<import('./composerInterface').ComposerProps['draftStore']>;
  readonly images: readonly ComposerImage[];
  readonly modelLabel: string;
  readonly selectedRouteModel: RouteModelChoice | null;
  readonly modelChoicePending?: boolean;
  /** The conversation's standing agent id, e.g. agent:prime:main. */
  readonly agentId: string;
  readonly waitingReply: WaitingReply | null;
  readonly olderHistory?: OlderTranscriptHistory;
}

export interface BoardPaneConversationProps {
  readonly view: BoardPaneConversationView;
  readonly inbox: InboxComposerControl;
  readonly noHost: boolean;
  readonly starting: boolean;
  /** The admission result Chat's send returns: null (or false) is a refusal, so the composer keeps the draft. */
  readonly onSend: (text: string, interrupt: boolean) => string | null | boolean | void;
  readonly onStop: () => void;
  readonly onDraft: (text: string) => void;
  readonly onRemoveImage?: (image: ComposerImage) => void;
  readonly onGiveBack: () => void;
  readonly renderToolCall: (segment: TranscriptToolCallSegment<ShellToolCall>, context?: TranscriptToolCallContext) => ReactNode;
  readonly onOpenLink?: (url: string) => void;
}

/**
 * The conversation in a Board pane: a header naming it with the one control
 * that gives the pane back, its transcript as it streams, and a composer that
 * sends to it. Model, thinking and access are chosen in Chat; the pane names
 * the model the next message goes to. Files are attached from Chat.
 */
export function BoardPaneConversation({ view, inbox, noHost, starting, onSend, onStop, onDraft, onRemoveImage, onGiveBack, renderToolCall, onOpenLink }: BoardPaneConversationProps) {
  const displayDefaults = useDisplayDefaults();
  const represented = useMemo(() => representedInboxIDs(view.messages), [view.messages]);
  const agentName = view.agentId.split(':')[1] || 'prime';
  const revision = `${transcriptRevision(view.messages)}:${inbox.chips.map((chip) => `${chip.item.item_id}:${chip.item.state}:${chip.submitting}:${chip.retryable}:${chip.error}`).join(',')}:${view.waitingReply?.operationId ?? ''}`;
  return <section className="boardPaneConversation" aria-label={`${view.title}, on the Board`} data-context-menu-pane={view.id} data-board-pane-conversation={view.id}>
    <header className="boardPaneConversation__header">
      <h3 className="boardPaneConversation__title" title={view.title}>{view.title}</h3>
      <button type="button" className="boardPaneConversation__giveBack target-size" aria-label="Take off Board" title="Take off Board" onClick={onGiveBack}>
        <svg width="10" height="10" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="M3 3l6 6M9 3l-6 6" /></svg>
      </button>
    </header>
    {view.note !== null ? <>
      <p className="boardPaneConversation__note" role="status">{view.note}</p>
      <PendingInbox control={inbox} />
    </> :
      <div className="boardPaneConversation__transcript">
        <TranscriptViewport key={view.id} olderHistory={view.olderHistory} revision={revision}>
          <Transcript messages={view.messages} renderToolCall={renderToolCall} parentConversationId={view.id} assistantLabel={view.agentId}
            onOpenLink={onOpenLink} pendingInbox={inbox} waitingReply={view.waitingReply} thinkingDefaultOpen={displayDefaults.showThinkingByDefault ?? true}
            localNotices={<PendingInbox control={{ ...inbox, chips: inbox.chips.filter((chip) => !represented.has(chip.item.item_id)) }} />} />
        </TranscriptViewport>
      </div>}
    <Composer onSend={(text, interrupt) => onSend(text, interrupt === true)} onStop={onStop} inbox={inbox} modelLabel={view.modelLabel}
      besideSend={<RunInBackgroundButton conversationId={view.id} surface="board" />} fieldNote={<RunInBackgroundNote conversationId={view.id} />}
      effortLevel={null} effortOverride="" effortSource="admin" accessTier={null} noHost={noHost} starting={starting}
      selectedRouteModel={view.selectedRouteModel} modelChoicePending={view.modelChoicePending} draftStore={view.draftStore} onValueChange={onDraft} images={view.images} onRemoveImage={onRemoveImage}
      placeholder={`Message ${agentName}…`} renderUsageStrip={() => <p className="boardPaneConversation__model">{view.modelLabel}</p>} />
  </section>;
}

export default BoardPaneConversation;
