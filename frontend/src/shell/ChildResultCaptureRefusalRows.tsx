import { useCallback, useEffect, useRef, useState } from 'react';
import { IdleBackoff, observeReply, scheduleIdle } from '../bridge/idleBackoff';
import type { HostClient } from '../bridge/client';
import type { ChildResultCaptureRefusal } from '../bridge/generated/childResult.gen';
import { stateFor } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { TranscriptRow } from './TranscriptRow';

export function ChildResultCaptureRefusalRows({ client, parentConversationId }: {
  readonly client: HostClient;
  readonly parentConversationId?: string;
}) {
  const [refusals, setRefusals] = useState<readonly ChildResultCaptureRefusal[]>([]);
  const inFlight = useRef(false);
  const idle = useRef(new IdleBackoff(10_000, 30_000));
  const refresh = useCallback(async () => {
    if (!parentConversationId) { setRefusals([]); return; }
    if (inFlight.current) return;
    inFlight.current = true;
    try {
      const found: ChildResultCaptureRefusal[] = [];
      let after = 0;
      for (;;) {
        const page = await client.readChildResultCaptureRefusals(parentConversationId, after, 100);
        found.push(...page.refusals);
        if (!page.has_more) break;
        if (page.through_sequence <= after) throw new Error('The child capture status cursor did not advance.');
        after = page.through_sequence;
      }
      observeReply(idle.current, found); setRefusals(found);
    } catch {
      // A failed background read keeps the last observed refusals; the bridge already logged the cause.
    } finally {
      inFlight.current = false;
    }
  }, [client, parentConversationId]);
  useEffect(() => {
    void refresh();
    idle.current.reset();
    return scheduleIdle(idle.current, () => { void refresh(); });
  }, [refresh]);
  return <>
    {refusals.map((refusal) => <CaptureRefusalRow key={refusal.refusal_id} refusal={refusal} />)}
  </>;
}

function CaptureRefusalRow({ refusal }: { readonly refusal: ChildResultCaptureRefusal }) {
  const [expanded, setExpanded] = useState(false);
  const state = stateFor('failed');
  const summary = `The child result could not be captured. ${refusal.cause}`;
  return <TranscriptRow kind="worker" stateKind="failed" glyph={<StatusIndicator state={state} showWord={false} />}
    name="subagent" summary={summary} stateWord="Not captured" stateColor={state.textColorToken}
    ariaLabel={`Worker result, capture refused: ${refusal.cause}`} expanded={expanded} onToggle={() => setExpanded((value) => !value)}>
    <div className="gormlinTranscript__workerReply">
      <p className="gormlinTranscript__text">The child result could not be captured because {refusal.cause}</p>
    </div>
    <details className="toolCallRow__resultDetails"><summary className="toolCallRow__resultDetailsSummary">Technical details</summary>
      <dl className="toolCallRow__resultDetailsBody">
        <dt>Outcome</dt><dd>Terminal capture refusal</dd>
        <dt>Child work</dt><dd>{refusal.child_work_origin_id}</dd>
        <dt>Cause</dt><dd>{refusal.cause_type}</dd>
        <dt>Source operation</dt><dd>{refusal.source.operation_id}</dd>
        <dt>Source receipt</dt><dd>{refusal.source.receipt_id}</dd>
        <dt>Refusal</dt><dd>{refusal.refusal_id}</dd>
      </dl>
    </details>
  </TranscriptRow>;
}
