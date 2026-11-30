import { failureSentence } from './failureSentence';
import { CodedMessage } from './CodedMessage';
import { useId, useRef } from 'react';
import { PLAN_MAX_CHARS, PLAN_MAX_REASON_CHARS } from '../bridge/planClient';
import type { GoalStep, PlanRecord } from '../bridge/generated/plan.gen';
import { GoalSteps } from '../goals/GoalSteps';
import { PlanStepsEditor, stepsProblem } from './PlanStepsEditor';
import { useSurroundingPlan, type PlanSurface } from './planSurface';
import { TranscriptMarkdown } from './TranscriptMarkdown';
import './PlanCard.css';
import { rowStateChild, useTranscriptRowValue } from './TranscriptRowState';

type Mode = 'view' | 'edit' | 'reject';
const messageOf = (cause: unknown): string => cause instanceof Error ? failureSentence(cause.message) : 'The host could not be reached.';
const length = (text: string): number => Array.from(text).length;
const EMPTY_STEPS: readonly GoalStep[] = [];

const STATE_WORD: Record<PlanRecord['state'], string> = {
  proposed: 'Waiting for your decision', approved: 'Approved', rejected: 'Rejected', superseded: 'Replaced by a newer plan',
};

function Decided({ record }: { readonly record: PlanRecord }) {
  return <>
    <p className="planCard__state" role="status">{STATE_WORD[record.state]}{record.edited_plan ? ' (edited)' : ''}</p>
    {record.approval && !record.approval.complete && !record.approval.abandoned ? <p className="planCard__error" role="alert">Approval is saved. Some effects need recovery: {record.approval.error || 'Approval was interrupted before completion.'}</p> : null}
    {record.approval?.abandoned ? <p className="planCard__note">Recovery was stopped. Applied access and goal changes were kept. No further recovery effects will be attempted; any uncertain outcome still needs inspection.</p> : null}
    {record.approval?.tier_done && record.approval.config_revision !== undefined ? <p className="planCard__note">Accepted access target observed: {record.approval.return_tier || 'conversation override cleared (use default)'}. Later independent access choices are preserved.</p> : null}
    {record.approval && !record.approval.complete ? <p className="planCard__note">Predecessors with unsettled outcomes: {Math.max(0, record.approval.predecessors.length - (record.approval.settled_predecessors?.length ?? 0))}. See any recovery error before taking further action.</p> : null}
    {record.state === 'rejected'  && record.reason ? <p className="planCard__reason"><strong>Reason:</strong> {record.reason}</p> : null}
    {record.state === 'approved' && record.goal_id ? <p className="planCard__note">A goal was created from this plan; its steps are in the goal panel above the composer.</p> : null}
    {record.state === 'approved' && record.replaced?.length ? <p className="planCard__note">Replaced goal: {record.replaced.map((old) => old.objective).join('; ')} (stopped).</p> : null}
    {record.state === 'approved' && record.goal_error ? <p className="planCard__error" role="alert">The plan is approved, but goal effects are incomplete: {record.goal_error}</p> : null}
  </>;
}

/** The plan the agent proposed, with the operator's decision. The text and the
 * decision come from transcript lines, so the card reads the same after a restart. */
export function PlanCard({ toolCallId, planText, declared, rowStateKey }: { readonly toolCallId: string; readonly planText: string;
  readonly rowStateKey: string;
  readonly declared: { readonly objective: string; readonly steps: readonly GoalStep[] } | null }) {
  const surface = useSurroundingPlan();
  const record = surface?.state?.plans.find((plan) => plan.tool_call_id === toolCallId);
  const shown = record?.edited_plan ?? record?.plan ?? planText;
  const open = record?.state === 'proposed';
  const recovering = Boolean(record?.approval && !record.approval.complete && !record.approval.abandoned);
  const shownObjective = record?.edited_objective ?? record?.objective ?? declared?.objective ?? '';
  const shownSteps: readonly GoalStep[] = record?.edited_steps ?? (record?.steps?.length ? record.steps : declared?.steps) ?? [];
  const identity = `${surface?.conversationId ?? ''}/${toolCallId}`;
  const stateKey = rowStateChild(rowStateChild(rowStateKey, surface?.conversationId ?? ''), toolCallId);
  const [objectiveDraft, setObjectiveDraft] = useTranscriptRowValue(stateKey, 'plan.objectiveDraft', '');
  const [stepsDraft, setStepsDraft] = useTranscriptRowValue<readonly GoalStep[]>(stateKey, 'plan.stepsDraft', EMPTY_STEPS);
  const [mode, setMode] = useTranscriptRowValue<Mode>(stateKey, 'plan.mode', 'view');
  const [draft, setDraft] = useTranscriptRowValue(stateKey, 'plan.draft', '');
  const [reason, setReason] = useTranscriptRowValue(stateKey, 'plan.reason', '');
  const [busy, setBusy] = useTranscriptRowValue(stateKey, 'plan.busy', false);
  const [error, setError] = useTranscriptRowValue<string | null>(stateKey, 'plan.error', null);
  const [unsent, setUnsent] = useTranscriptRowValue<string | null>(stateKey, 'plan.unsent', null);
  const editId = useId(); const objectiveId = useId(); const reasonId = useId(); const errorId = useId();

  const current = useRef(identity);
  current.current = identity;
  const settle = async (decision: 'approve' | 'reject' | 'stop_recovery', surfaceNow: PlanSurface, extra: { editedPlan?: string; editedObjective?: string; editedSteps?: readonly GoalStep[]; reason?: string; recreateMissingGoal?: boolean }) => {
    const started = identity;
    setBusy(true); setError(null);
    try {
      const decided = await surfaceNow.decide({ toolCallId, decision, ...extra });
      if (current.current !== started) return;
      setMode('view');
      if (decided.message && surfaceNow.send(decided.message) === null) setUnsent(decided.message);
    } catch (cause) { if (current.current === started) setError(messageOf(cause)); }
    finally { if (current.current === started) setBusy(false); }
  };
  const retrySend = (surfaceNow: PlanSurface) => {
    if (unsent !== null && surfaceNow.send(unsent) !== null) setUnsent(null);
  };

  const editedTooLong = length(draft) > PLAN_MAX_CHARS;
  const editProblem = stepsProblem(stepsDraft) ?? (objectiveDraft.trim() === '' ? 'The objective is empty.' : null);
  const reasonTooLong = length(reason) > PLAN_MAX_REASON_CHARS;
  return <section className="planCard" role="group" aria-label={`Plan${record ? `: ${STATE_WORD[record.state]}` : ''}`} data-state={record?.state ?? 'none'}>
    <h3 className="planCard__title">Plan</h3>
    {mode === 'edit'
      ? <div className="planCard__field">
        <label htmlFor={objectiveId}>Objective</label>
        <input id={objectiveId} className="planCard__objectiveInput" type="text" value={objectiveDraft} onChange={(event) => setObjectiveDraft(event.target.value)} />
        <label>Steps (these become the goal's checklist)</label>
        <PlanStepsEditor steps={stepsDraft} onChange={setStepsDraft} />
        {editProblem ? <span className="planCard__count" role="status">{editProblem}</span> : null}
        <label htmlFor={editId}>Edit the plan, then approve it</label>
        <textarea id={editId} value={draft} rows={14} onChange={(event) => setDraft(event.target.value)} aria-describedby={error ? errorId : undefined} />
        <span className="planCard__count" aria-live="polite">{length(draft)} of {PLAN_MAX_CHARS} characters</span>
      </div>
      : <>
        {shownObjective ? <p className="planCard__objective">Objective: {shownObjective}</p> : null}
        <div className="planCard__text"><TranscriptMarkdown text={shown} /></div>
        {shownSteps.length > 0 ? <GoalSteps steps={shownSteps} label="Plan steps" /> : null}
      </>}
    {record && !open ? <Decided record={record} /> : null}
    {!record && surface ? <p className="planCard__state" role="status">This plan has no saved decision state yet.</p> : null}
    {open && surface?.replacesGoal ? <p className="planCard__note" role="status">Approving this plan replaces the current goal "{surface.replacesGoal}": that goal is stopped and the new one takes its place.</p> : null}
    {surface?.approveBlocked && open ? <p className="planCard__note">{surface.approveBlocked}</p> : null}
    {mode === 'reject' && <div className="planCard__field">
      <label htmlFor={reasonId}>Why are you rejecting this plan? The agent will read it.</label>
      <textarea id={reasonId} value={reason} rows={3} onChange={(event) => setReason(event.target.value)} aria-describedby={error ? errorId : undefined} />
      <span className="planCard__count" aria-live="polite">{length(reason)} of {PLAN_MAX_REASON_CHARS} characters</span>
    </div>}
    {error ? <p className="planCard__error" id={errorId} role="alert"><CodedMessage text={error} /></p> : null}
    {unsent !== null && surface ? <div className="planCard__actions">
      <p className="planCard__error" role="alert">The decision is saved, but the message to the agent was not sent.</p>
      <button type="button" className="target-size" onClick={() => retrySend(surface)}>Send the decision to the agent</button>
    </div> : null}
    {record?.approval?.complete && surface && unsent === null ? <div className="planCard__actions"><button type="button" className="target-size" disabled={busy}
      onClick={() => void settle('approve', surface, {})}>Send approved plan to the agent</button></div> : null}
    {recovering && surface ? <div className="planCard__actions"><button type="button" className="planCard__primary target-size" disabled={busy}
      onClick={() => void settle('approve', surface, { recreateMissingGoal: record?.approval?.missing_goal === true })}>{record?.approval?.missing_goal ? 'Create missing plan goal (may restore a deleted goal)' : 'Resume approved plan'}</button><button type="button" className="target-size" disabled={busy}
      onClick={() => void settle('stop_recovery', surface, {})}>Stop recovery (keep applied changes)</button></div> : null}
    {open && surface ? <div className="planCard__actions">
      {mode === 'view' && <>
        <button type="button" className="planCard__primary target-size" disabled={busy || surface.approveBlocked !== null}
          onClick={() => void settle('approve', surface, {})}>Approve</button>
        <button type="button" className="target-size" disabled={busy || surface.approveBlocked !== null}
          onClick={() => { setDraft(shown); setObjectiveDraft(shownObjective); setStepsDraft(shownSteps); setMode('edit'); }}>Edit then approve</button>
        <button type="button" className="target-size" disabled={busy} onClick={() => { setReason(''); setMode('reject'); }}>Reject with a reason</button>
      </>}
      {mode === 'edit' && <>
        <button type="button" className="planCard__primary target-size" disabled={busy || draft.trim() === '' || editedTooLong || editProblem !== null}
          onClick={() => void settle('approve', surface, { editedPlan: draft, editedObjective: objectiveDraft, editedSteps: stepsDraft })}>Approve edited plan</button>
        <button type="button" className="target-size" disabled={busy} onClick={() => setMode('view')}>Cancel edit</button>
      </>}
      {mode === 'reject' && <>
        <button type="button" className="planCard__primary target-size" disabled={busy || reason.trim() === '' || reasonTooLong}
          onClick={() => void settle('reject', surface, { reason })}>Send rejection</button>
        <button type="button" className="target-size" disabled={busy} onClick={() => setMode('view')}>Cancel</button>
      </>}
    </div> : null}
  </section>;
}
