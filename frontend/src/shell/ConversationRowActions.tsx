import { useState } from 'react';
import { typedErrorOf } from './transcriptModel';
import './ConversationRowActions.css';

export function failureText(error: unknown, fallback: string): string {
  return typedErrorOf(error)?.message ?? (error instanceof Error ? error.message : fallback);
}

/** Delete with an inline "are you sure" in the row itself: no dialog, no window.confirm. */
export function DeleteWithConfirm({ title, onDelete, onFailed }: {
  readonly title: string; readonly onDelete: () => Promise<void>; readonly onFailed: (text: string) => void;
}) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try { await onDelete(); }
    catch (error) { onFailed(failureText(error, 'Delete failed.')); setConfirming(false); }
    finally { setBusy(false); }
  };
  if (!confirming) return <button type="button" className="conversationRowActions__button target-size" aria-label={`Delete ${title}`} onClick={() => setConfirming(true)}>Delete</button>;
  return <span className="conversationRowActions__confirm" role="group" aria-label={`Confirm delete ${title}`}>
    <span>Delete for good?</span>
    <button type="button" className="conversationRowActions__danger target-size" disabled={busy} onClick={() => void run()}>Delete</button>
    <button type="button" className="conversationRowActions__button target-size" disabled={busy} onClick={() => setConfirming(false)}>Keep</button>
  </span>;
}

/** Archive and Delete for one saved conversation. */
export function ConversationRowActions({ title, onArchive, onDelete, onFailed }: {
  readonly title: string; readonly onArchive: () => Promise<void>; readonly onDelete: () => Promise<void>;
  readonly onFailed: (text: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const archive = async () => {
    setBusy(true);
    try { await onArchive(); }
    catch (error) { onFailed(failureText(error, 'Archive failed.')); }
    finally { setBusy(false); }
  };
  return <>
    <button type="button" className="conversationRowActions__button target-size" disabled={busy} aria-label={`Archive ${title}`} onClick={() => void archive()}>Archive</button>
    <DeleteWithConfirm title={title} onDelete={onDelete} onFailed={onFailed} />
  </>;
}
