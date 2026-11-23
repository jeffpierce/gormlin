import { useEffect, useRef } from 'react';
import { busyControlProps } from '../primitives/keyboard/busyActivation';
import '../primitives/target-size/target-size.css';
import { useBackgroundCallsContext } from './backgroundCallsContext';
import { backgroundShortcut, movedJobOf, type BackgroundSurface } from './backgroundCallsModel';
import type { ShellToolCall } from './transcriptModel';
import './RunInBackground.css';

/**
 * Beside Stop in a composer: moves every command this conversation's turn is
 * waiting on to the background. Present only while there is one.
 */
export function RunInBackgroundButton({ conversationId, surface }: { readonly conversationId: string | undefined; readonly surface: BackgroundSurface }) {
  const background = useBackgroundCallsContext();
  const state = background?.forConversation(conversationId);
  const visible = background !== null && conversationId !== undefined && state !== undefined && state.count > 0;
  // The composer whose button had focus: when the button goes (nothing left to
  // move), the keyboard goes back to that composer's message box, not nowhere.
  const home = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (visible || home.current === null) return;
    const field = home.current.querySelector<HTMLElement>('[data-conversation-input]');
    home.current = null;
    if (document.activeElement === null || document.activeElement === document.body) field?.focus();
  }, [visible]);
  if (!visible) return null;
  // The visible words are the accessible name; the title says what it acts on.
  const what = state.count === 1 ? 'the command this turn is waiting on' : `all ${state.count} commands this turn is waiting on`;
  return <button type="button" className="runInBackground__composer target-size" title={`Run ${what} in the background (${backgroundShortcut.text})`}
    aria-keyshortcuts={backgroundShortcut.aria} {...busyControlProps(state.busy)}
    onFocus={(event) => { home.current = event.currentTarget.closest<HTMLElement>('.gormlinComposer'); }}
    onBlur={() => { home.current = null; }}
    onClick={() => { if (!state.busy) background.run(conversationId, { trigger: 'composer', surface }); }}>
    {state.count === 1 ? 'Run in background' : `Run ${state.count} in background`}
  </button>;
}

/** What the last press did, in one sentence, under the composer for a few seconds. */
export function RunInBackgroundNote({ conversationId }: { readonly conversationId: string | undefined }) {
  const text = useBackgroundCallsContext()?.notice(conversationId) ?? null;
  return text === null ? null : <p className="gormlinComposer__imageNote runInBackground__note">{text}</p>;
}

/**
 * The same action on a running command's transcript row, and on a command that
 * was moved, the way to find it: the Jobs list.
 */
export function BackgroundRowAction({ toolCall }: { readonly toolCall: ShellToolCall }) {
  const background = useBackgroundCallsContext();
  if (background === null || toolCall.kind !== 'live-tool-call') return null;
  const call = background.forToolCall(toolCall.toolCallId);
  if (toolCall.status === 'running' && call !== undefined && (call.phase === 'ready' || call.phase === 'sending')) {
    const busy = call.phase === 'sending';
    return <button type="button" className="runInBackground__row target-size"
      title={`Run this command in the background (${backgroundShortcut.text})`} {...busyControlProps(busy)}
      onClick={(event) => {
        // One renderer serves Chat and Board panes; the row's place says which.
        const surface: BackgroundSurface = event.currentTarget.closest('[data-board-pane-conversation]') ? 'board' : 'chat';
        if (!busy) background.run(call.conversationId, { trigger: 'row', surface, toolCallId: call.toolCallId });
      }}>
      Run in background
    </button>;
  }
  if (toolCall.status === 'done' && movedJobOf(toolCall.result) !== null) {
    return <button type="button" className="runInBackground__row target-size" title="Open Jobs, where this command is listed"
      onClick={background.openJobs}>Open in Jobs</button>;
  }
  return null;
}
