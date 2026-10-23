import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ChildResultCaptureRefusal } from '../bridge/childResultWire';
import { stateFor } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { TranscriptLocalNotice } from './TranscriptLocalNotice';
import { TranscriptRow } from './TranscriptRow';

export function ChildResultCaptureRefusalRows({ client, parentConversationId }: {
  readonly client: HostClient;
  readonly parentConversationId?: string;
}) {
  const [refusals, setRefusals] = useState<readonly ChildResultCaptureRefusal[]>([]);
  const [error, setError] = useState(false);
  const inFlight = useRef(false);
  const refresh = useCallback(async () => {
    if (!parentConversationId) { setRefusals([]); setError(false); return; }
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
      setRefusals(found); setError(false);
    } catch {
      setError(true);
    } finally {
      inFlight.current = false;
    }
  }, [client, parentConversationId]);
  useEffect(() => {
    void refresh();
    const timer = setInterval(() => { void refresh(); }, 10_000);
    return () => clearInterval(timer);
  }, [refresh]);
  return <>
    {refusals.map((refusal) => <CaptureRefusalRow key={refusal.refusal_id} refusal={refusal} />)}
    {error && <TranscriptLocalNotice message="Child result capture status could not be loaded. The conversation can be refreshed to try again." action="Refresh child results" onAction={() => { void refresh(); }} />}
  </>;
}

function CaptureRefusalRow({ refusal }: { readonly refusal: ChildResultCaptureRefusal }) {
  const [expanded, setExpanded] = useState(false);
  const state = stateFor('unknown');
  const summary = `The child result could not be captured. ${refusal.cause}`;
  return <TranscriptRow kind="worker" stateKind="unknown" glyph={<StatusIndicator state={state} showWord={false} />}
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
