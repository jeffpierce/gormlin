import { useLayoutEffect, useRef, type ChangeEvent } from 'react';
import type { AgentRuntimeDraft, RuntimeField, RuntimeProblem } from './agentRuntime';

export interface StandingAgentRuntimeProps {
  readonly draft: AgentRuntimeDraft;
  readonly disabled: boolean;
  readonly onChange: (next: AgentRuntimeDraft) => void;
  /** The value Save refused: its message shows under that field, which is opened, focused and scrolled into view. */
  readonly problem: RuntimeProblem | null;
}

const EFFORTS = ['minimal', 'low', 'medium', 'high', 'max'];
type FieldElement = HTMLInputElement | HTMLTextAreaElement;

/** Per-agent overrides of the General defaults. Empty means inherit; saved with the agent's Save button. */
export function StandingAgentRuntime({ draft, disabled, onChange, problem }: StandingAgentRuntimeProps) {
  const active = Object.values(draft).some((value) => value.trim() !== '');
  const details = useRef<HTMLDetailsElement>(null);
  const elements = useRef<Partial<Record<RuntimeField, FieldElement | null>>>({});
  // The section opens itself when the agent has overrides and only the person closes it, so
  // emptying the last value while correcting it never collapses the field being typed in.
  useLayoutEffect(() => { if (active && details.current) details.current.open = true; }, [active]);
  useLayoutEffect(() => {
    if (!problem) return;
    const target = elements.current[problem.field];
    if (!details.current || !target) {
      console.warn('admin.agents.runtime.focus_missed', { field: problem.field, cause: 'field_not_rendered', effect: 'message shown at the field without moving focus' });
      return;
    }
    const opened = !details.current.open;
    details.current.open = true;
    target.focus({ preventScroll: true });
    target.scrollIntoView({ block: 'center' });
    console.info('admin.agents.runtime.field_focused', { field: problem.field, cause: problem.cause, opened });
  }, [problem]);
  const field = (key: RuntimeField) => ({
    ref: (element: FieldElement | null) => { elements.current[key] = element; },
    value: draft[key], disabled,
    onChange: (event: ChangeEvent<FieldElement>) => onChange({ ...draft, [key]: event.target.value }),
    'aria-invalid': problem?.field === key || undefined,
    'aria-describedby': problem?.field === key ? `agent-runtime-${key}-error` : undefined,
  });
  const error = (key: RuntimeField) => problem?.field === key
    ? <small id={`agent-runtime-${key}-error`} className="standingAgents__fieldError" role="alert">{problem.message}</small> : null;
  return <details ref={details} className="standingAgents__runtime">
    <summary>Runtime overrides{active ? ' (set)' : ''}</summary>
    <p className="standingAgents__note">Leave a field empty to use the General defaults. These are read by the agent's next turn.</p>
    <label><span>Model</span><input {...field('model')} autoComplete="off" placeholder="Provider model id" /></label>{error('model')}
    <label><span>Fallback models (one per line, tried in order)</span><textarea {...field('fallbacks')} rows={3} /></label>
    <label><span>Effort</span><input {...field('effort')} list="standing-agent-efforts" autoComplete="off" placeholder="Inherit" /></label>{error('effort')}
    <datalist id="standing-agent-efforts">{EFFORTS.map((effort) => <option key={effort} value={effort} />)}</datalist>
    <label><span>Max tokens</span><input {...field('maxTokens')} inputMode="numeric" autoComplete="off" placeholder="Inherit" /></label>{error('maxTokens')}
    <label><span>Context window</span><input {...field('contextWindow')} inputMode="numeric" autoComplete="off" placeholder="Inherit" /></label>{error('contextWindow')}
    <label><span>Temperature (0 to 2)</span><input {...field('temperature')} inputMode="decimal" autoComplete="off" placeholder="Inherit" /></label>{error('temperature')}
    <label><span>Personal Palace database</span><input {...field('database')} autoComplete="off" placeholder="Default database" /></label>{error('database')}
  </details>;
}
