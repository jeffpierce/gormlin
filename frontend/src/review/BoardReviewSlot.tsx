import { useEffect, useRef, useState } from 'react';
import { ArtifactViewer } from '../artifacts/ArtifactViewer';
import { artifactOpened } from '../artifacts/artifactHelpers';
import { useArtifactSurface } from '../artifacts/artifactSurface';
import type { ArtifactReceipt } from '../artifacts/artifactTypes';
import { useStableReceipt } from '../artifacts/useStableReceipt';
import { reportRenderFailure, reportRenderOk } from '../artifacts/artifactFailureGate';
import { ReviewPane, type ReviewAttributionProjection } from './ReviewPane';
import type { ReviewModel } from './useReview';
import '../artifacts/artifacts.css';

/**
 * The Board's review slot. With no change pending it shows the active conversation's selected artifact, or its newest;
 * with nothing to show it is the review pane's own "No change to review." A change that IS pending keeps the slot: the
 * slot then offers Change | Artifact with Change selected and the change's state on its tab, and a new pending change
 * always brings Change back. An artifact never takes the place of a review that is waiting.
 */
export function BoardReviewSlot({ model, projection, onSelectRetained, onClose }: {
  readonly model: ReviewModel; readonly projection?: ReviewAttributionProjection; readonly onSelectRetained?: (runId: string, proposalId: string) => void; readonly onClose?: () => void;
}) {
  const surface = useArtifactSurface();
  const register = surface?.registerSlot;
  useEffect(() => register?.(), [register]);
  const client = surface?.client;
  const conversationId = surface?.conversationId;
  const visible = surface?.boardSlotVisible === true;
  const revision = surface?.revision ?? 0;
  const [latest, setLatest] = useState<ArtifactReceipt | null>(null);
  useEffect(() => {
    setLatest(null);
    if (!client || !conversationId || !visible) return undefined;
    let active = true;
    void client.list({ conversation: conversationId }).then((rows) => {
      if (!active) return;
      reportRenderOk({ stage: 'list' });
      setLatest([...rows].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))[0] ?? null);
    }).catch((cause: unknown) => {
      if (!active) return;
      reportRenderFailure(cause instanceof Error ? cause.message || cause.name : 'list_failed', 'board', { conversation: conversationId, digest: 'unavailable', family: 'unknown', size: 0, surface: 'board_slot' }, 'list');
    });
    return () => { active = false; };
  }, [client, conversationId, visible, revision]);
  const selection = surface?.selection ?? null;
  const artifact = useStableReceipt(selection?.receipt ?? latest);
  const proposal = model.proposal;
  const pending = proposal !== null;
  const [tab, setTab] = useState<'change' | 'artifact'>('change');
  const proposalId = proposal?.proposal_id ?? '';
  useEffect(() => { setTab('change'); }, [proposalId]);
  const viewerShown = artifact !== null && (!pending || tab === 'artifact');
  // artifact.opened is said once per choice, and only when the choice is actually in front of the operator.
  const opened = useRef(0);
  useEffect(() => {
    if (!viewerShown || !selection || selection.nonce === opened.current || selection.receipt.id !== artifact?.id) return;
    opened.current = selection.nonce;
    artifactOpened(selection.receipt, 'board_slot', selection.cause);
  }, [viewerShown, selection, artifact]);
  const viewer = artifact && client ? <ArtifactViewer key={artifact.id} receipt={artifact} client={client} surface="board_slot" /> : null;
  if (!pending || !viewer) return <ReviewPane model={model} projection={projection} onSelectRetained={onSelectRetained} onClose={onClose} emptyState={viewer ?? undefined} />;
  const state = proposal.state.replace(/_/g, ' ');
  return <div className="boardArtifactSlot">
    <div className="boardArtifactSlot__tabs" role="tablist" aria-label="Change and artifact">
      <button type="button" role="tab" aria-selected={tab === 'change'} onClick={() => setTab('change')}>Change<span className="boardArtifactSlot__dot"> · {state}</span></button>
      <button type="button" role="tab" aria-selected={tab === 'artifact'} onClick={() => setTab('artifact')}>Artifact{selection && selection.receipt.id === artifact?.id && tab === 'change' && selection.cause !== 'library_select' ? <span className="boardArtifactSlot__dot" aria-label="new"> •</span> : null}</button>
    </div>
    <div className="boardArtifactSlot__panel" role="tabpanel">
      {tab === 'change' ? <ReviewPane model={model} projection={projection} onSelectRetained={onSelectRetained} onClose={onClose} />
        : <><p className="boardArtifactSlot__empty" role="status">{proposal.state === 'shown' ? 'A diff is open here.' : `A change is waiting for review (${state}).`} <button type="button" onClick={() => setTab('change')}>Show change</button></p>{viewer}</>}
    </div>
  </div>;
}
