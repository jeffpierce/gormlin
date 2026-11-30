import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import { transportDropCause } from '../bridge/transportDropCause';
import type { HostClient } from '../bridge/client';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { ChildResultCaptureRefusal } from '../bridge/generated/childResult.gen';
import { stateFor } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { TranscriptRow } from './TranscriptRow';

export function ChildResultCaptureRefusalRows({ client, parentConversationId }: {
  readonly client: HostClient;
  readonly parentConversationId?: string;
}) {
  const [refusals, setRefusals] = useState<readonly ChildResultCaptureRefusal[]>([]);
  // A failed read of this history is the host's own state: it is logged once per cause, never drawn, and read again on the next push.
  const reported = useRef('');
  const setError = useCallback((cause: string) => {
    if (cause === reported.current) return;
    reported.current = cause;
    if (cause) reportActiveUIEvent({ level: 'warn', event: 'chat.state.child_failures_unread', surface: 'chat', cause,
      ...(parentConversationId ? { conversation_id: parentConversationId } : {}) });
  }, [parentConversationId]);
  const session = useMemo(() => ({ active: false, generation: 0, dirty: false, inFlight: null as Promise<void> | null }), [client, parentConversationId]);
  const latest = useRef(session); latest.current = session;
  const refresh = useCallback((): Promise<void> => {
    if (!session.active || !parentConversationId) return Promise.resolve();
    if (session.inFlight) { session.dirty = true; return session.inFlight; }
    const generation = session.generation;
    const live = () => session.active && session.generation === generation && latest.current === session;
    const task = Promise.resolve().then(async () => {
      try { do {
        session.dirty = false;
        try {
          const found: ChildResultCaptureRefusal[] = [];
          let after = 0;
          let epoch = '';
          for (;;) {
            const page = await client.readChildResultCaptureRefusals(parentConversationId, after, 100, epoch);
            if (!live()) return;
            if (!page.cursor_epoch || (epoch && epoch !== page.cursor_epoch)) throw new Error('The child failure history changed while it was read.');
            epoch = page.cursor_epoch;
            found.push(...page.refusals);
            if (!page.has_more) break;
            if (page.through_sequence <= after) throw new Error('The child capture status cursor did not advance.');
            after = page.through_sequence;
          }
          if (live()) { setRefusals(found); setError(''); }
        } catch (cause) {
          // A dropped socket is recorded once by the reconnect and this history is read again on the
          // next push; a host refusal or a cursor defect is still this read's to report.
          if (live()) setError(transportDropCause(cause) !== null ? ''
            : cause instanceof Error ? cause.message : 'Child failure history could not be read.');
        }
      } while (live() && session.dirty);
      } finally { if (session.inFlight === task) session.inFlight = null; }
    });
    session.inFlight = task;
    return task;
  }, [client, parentConversationId, session, setError]);
  useEffect(() => {
    session.active = true; session.generation += 1;
    setRefusals([]); setError('');
    const stop = subscribePushedRead(client, 'child_capture_refusals', refresh, { scope: parentConversationId });
    return () => { session.active = false; session.generation += 1; session.dirty = false; session.inFlight = null; stop(); };
  }, [client, parentConversationId, refresh, session, setError]);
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
