import { useState } from 'react';
import type { PendingInboxChip } from './useConversationInbox';
import { ChildResultCard } from './ChildResultInput';
import { TranscriptMarkdown } from './TranscriptMarkdown';
import { TranscriptOperatorText } from './TranscriptPlainText';
import { reviewFeedbackText } from './reviewFeedbackInput';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import './PendingInbox.css';

export interface InboxComposerControl {
  readonly chips: readonly PendingInboxChip[];
  readonly busy: boolean;
  readonly interrupt: () => Promise<void>;
  readonly escape: () => boolean;
  readonly edit: (chip: PendingInboxChip, text: string) => Promise<void>;
  readonly remove: (chip: PendingInboxChip) => Promise<void>;
  readonly retry: (chip: PendingInboxChip) => Promise<void>;
  readonly restore: (chip: PendingInboxChip, text?: string) => Promise<void>;
  readonly pauseEdit: (chip: PendingInboxChip) => void;
  readonly cancelEdit: (chip: PendingInboxChip) => void;
}

const textOf = (chip: PendingInboxChip) => chip.item.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n');
const deliveryUncertain = (chip: PendingInboxChip) => ['host_interrupted_delivery_unknown', 'provider_handoff_unconfirmed'].includes(chip.item.cause ?? '');
const moving = (chip: PendingInboxChip) => ['rollover_settlement_pending', 'rollover_io_unknown'].includes(chip.item.cause ?? '');
const reconcilingClaim = (chip: PendingInboxChip) => ['inbox_claim_recovery_pending', 'inbox_claim_io_unknown'].includes(chip.item.cause ?? '');
const startingBatch = (chip: PendingInboxChip) => ['inbox_start_checking', 'inbox_start_unknown', 'inbox_start_recovery_unavailable'].includes(chip.item.cause ?? '');
const saveUnknown = (chip: PendingInboxChip) => ['rollover_io_unknown', 'inbox_claim_io_unknown', 'inbox_start_unknown', 'inbox_start_recovery_unavailable'].includes(chip.item.cause ?? '');
const statusOf = (chip: PendingInboxChip) => chip.error ? chip.error
  : deliveryUncertain(chip) ? 'Delivery uncertain'
  : chip.item.cause === 'inbox_start_recovery_unavailable' ? 'Admission check unavailable'
  : saveUnknown(chip) ? 'Saved outcome unknown'
  : moving(chip) ? 'Moving to continued conversation'
  : startingBatch(chip) ? 'Preparing queued messages'
  : reconcilingClaim(chip) ? 'Checking saved delivery'
  : chip.submitting || chip.held || chip.item.state === 'preparing' ? 'Sending'
    : chip.item.state === 'failed' && ['ERR-CANCELLED', 'cancelled_before_handoff'].includes(chip.item.cause ?? '') ? 'Stopped'
    : chip.item.state === 'failed' ? 'Delivery failed' : chip.item.state === 'removed' ? 'Removed' : 'Queued';
const stateOf = (chip: PendingInboxChip) => saveUnknown(chip) ? 'interrupted' : chip.error || chip.submitting || chip.held
  || ['pending', 'preparing'].includes(chip.item.state) ? 'pending'
    : deliveryUncertain(chip) ? 'interrupted'
    : chip.item.state === 'failed' && ['ERR-CANCELLED', 'cancelled_before_handoff'].includes(chip.item.cause ?? '') ? 'cancelled'
      : chip.item.state === 'failed' ? 'failed' : 'cancelled';
const editable = (chip: PendingInboxChip) => !moving(chip) && !reconcilingClaim(chip) && !startingBatch(chip) && !chip.submitting && !chip.error && (chip.held || chip.item.state === 'pending');
const actionable = (chip: PendingInboxChip) => moving(chip) || reconcilingClaim(chip) || startingBatch(chip) || editable(chip) || chip.item.state === 'failed' || chip.item.state === 'removed' || Boolean(chip.error);

/** A shared batch heading needs one copy of an identical passive status.
 * Every actionable item keeps its own controls and original inbox identity. */
export function PendingInboxStatuses({ chips, control }: { chips: readonly PendingInboxChip[]; control: InboxComposerControl }) {
  const passive = new Set<string>();
  return <>{chips.filter((chip) => {
    if (actionable(chip)) return true;
    const status = statusOf(chip);
    if (passive.has(status)) return false;
    passive.add(status); return true;
  }).map((chip) => <PendingInboxStatus key={chip.item.item_id} chip={chip} control={control} />)}</>;
}

/** Message actions live with that message's heading. Opening these controls
 * never creates another delivery path or duplicates its content. */
export function PendingInboxStatus({ chip, control }: { chip: PendingInboxChip; control: InboxComposerControl }) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [error, setError] = useState('');
  const [checkStatus, setCheckStatus] = useState('');
  const [busy, setBusy] = useState(false);
  const canEdit = editable(chip);
  const act = async (action: Promise<void>) => {
    setBusy(true);
    try { await action; setError(''); setEditing(false); }
    catch (failure) { setError(failure instanceof Error ? failure.message : 'The pending message could not be changed.'); }
    finally { setBusy(false); }
  };
  if (!actionable(chip)) return <span className="pendingInbox__status" role="status"><StatusIndicator state={stateFor(stateOf(chip))} showWord={false} />{statusOf(chip)}</span>;
  return <details className="pendingInbox__actions">
    <summary className="target-size"><span className="pendingInbox__state"><StatusIndicator state={stateFor(stateOf(chip))} showWord={false} />{statusOf(chip)}</span></summary>
    <div className="pendingInbox__actionBody">
      {chip.item.cause && <span role={moving(chip) || reconcilingClaim(chip) || startingBatch(chip) ? 'status' : undefined}>{deliveryUncertain(chip) ? 'Delivery was not confirmed. This message may already have reached the model. It will not be sent again automatically.' : chip.item.cause === 'inbox_start_recovery_unavailable' ? 'The original admission cannot currently be checked. Its outcome is unknown and the message remains held.' : saveUnknown(chip) ? 'The saved outcome is unknown. Review this conversation before trying again; this message is held.' : startingBatch(chip) ? 'The queued messages are being prepared together. Their controls will be available after this check finishes.' : moving(chip) ? 'The saved message is being moved. The host will retry automatically; its controls will be available when the move is resolved.' : reconcilingClaim(chip) ? 'The host is checking a saved delivery attempt. It will retry the check automatically before this message can be changed or sent.' : chip.item.cause}</span>}
      {editing ? <><textarea aria-label="Edit pending message" value={draft} onChange={(event) => setDraft(event.target.value)} />
        <button type="button" disabled={busy || !canEdit} onClick={() => void act(control.edit(chip, draft))}>Save</button>
        <button type="button" disabled={busy} onClick={() => { control.cancelEdit(chip); setEditing(false); }}>Cancel edit</button>
        {!canEdit && <button type="button" disabled={busy} onClick={() => void act(control.restore(chip, draft))}>Copy edits to composer</button>}
      </> : canEdit && <button type="button" disabled={busy} onClick={() => { control.pauseEdit(chip); setDraft(textOf(chip)); setEditing(true); }}>Edit</button>}
      {canEdit && <button type="button" disabled={busy} onClick={() => void act(control.remove(chip))}>Remove</button>}
      {(chip.item.state === 'failed' || chip.item.state === 'removed') && <button type="button" disabled={busy} onClick={() => void act(control.restore(chip))}>Restore to composer</button>}
      {chip.item.state === 'failed' && <button type="button" disabled={busy} onClick={() => void act(control.remove(chip))}>Dismiss</button>}
      {chip.error && <button type="button" disabled={busy || chip.submitting} onClick={() => void act(control.retry(chip))}>Check saved submission</button>}
      {['inbox_start_unknown', 'inbox_start_recovery_unavailable'].includes(chip.item.cause ?? '') && <button type="button" disabled={busy} onClick={() => { setCheckStatus(''); void act(control.retry(chip).then(() => setCheckStatus('Check requested. If the outcome remains unknown, the original message stays held.'))); }}>Check saved admission</button>}
      {startingBatch(chip) && checkStatus && <span role="status">{checkStatus}</span>}
      {(error || chip.error) && <span role="alert">{error || chip.error}</span>}
    </div>
  </details>;
}

export function PendingInbox({ control }: { control?: InboxComposerControl }) {
  if (!control || control.chips.length === 0) return null;
  return <>{control.chips.map((chip) => {
    const text = reviewFeedbackText(chip.item) ?? textOf(chip);
    const images = chip.item.content.blocks.filter((block) => block.type === 'image').length;
    const files = chip.item.content.blocks.filter((block) => block.type === 'document').length;
    const child = 'child_result' in chip.item ? <ChildResultCard declaration={chip.item.child_result} itemID={chip.item.item_id} content={text} /> : null;
    return <article className="gormlinTranscript__message pendingInbox__message" data-role="user" key={chip.item.item_id} data-inbox-item={chip.item.item_id}
      data-context-menu-message-id={chip.item.item_id} data-context-menu-markdown={text}
      data-context-menu-failed={chip.item.state === 'failed' ? 'true' : 'false'}>
      <div className="gormlinTranscript__heading"><span className="gormlinTranscript__roleLabel">{chip.item.origin === 'operator' ? 'You' : chip.item.origin === 'agent' ? 'Worker result' : chip.item.origin === 'job' ? 'Job result' : 'Automated input'}</span><PendingInboxStatus chip={chip} control={control} /></div>
      <div className="gormlinTranscript__segments" data-context-menu-message-content="">{child ?? (chip.item.origin === 'operator' ? <TranscriptOperatorText text={text} /> : <TranscriptMarkdown text={text} />)}{images > 0 && <span className="pendingInbox__images">{images} attached image{images === 1 ? '' : 's'}</span>}{files > 0 && <span className="pendingInbox__images">{files} attached file{files === 1 ? '' : 's'}</span>}</div>
    </article>;
  })}</>;
}
