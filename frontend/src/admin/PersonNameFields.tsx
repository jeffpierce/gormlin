import { personNameProblem } from '../onboarding/personName';

const HELP = 'Your agents call you by this name, starting with your next message.';

/**
 * Admin › General's "What to call you": General's person_name, the value setup's "What should … call you?" writes.
 * It is saved with the page's other fields; the same rule as setup and the host decides what can be saved.
 */
export function PersonNameFields({ draft, saved, disabled, onChange }: {
  readonly draft: string;
  readonly saved: string;
  readonly disabled: boolean;
  readonly onChange: (next: string) => void;
}) {
  const changed = draft !== saved;
  const problem = personNameProblem(draft);
  return <section className="generalPanel__section" aria-labelledby="general-section-you">
    <div className="generalPanel__sectionHead"><h3 id="general-section-you">You{changed && <span className="generalPanel__sectionBadge">Unsaved</span>}</h3><span>How your agents address you.</span></div>
    <div className="generalPanel__grid"><div className={`generalPanel__field${changed ? ' generalPanel__field--dirty' : ''}`} style={{ gridColumn: 'span 3' }}>
      <label className="generalPanel__label" htmlFor="general-you-what-to-call-you">What to call you<span className="generalPanel__dirty" aria-label="Unsaved change" /></label>
      <input id="general-you-what-to-call-you" className="generalPanel__control" value={draft} disabled={disabled} autoComplete="nickname" spellCheck={false}
        aria-invalid={problem ? true : undefined} aria-describedby="general-you-help general-you-problem" onChange={(event) => onChange(event.target.value)} />
      <span id="general-you-help" className="generalPanel__help">{HELP}</span>
      <span id="general-you-problem" className="generalPanel__fieldProblem" aria-live="polite">{problem}</span>
    </div></div>
  </section>;
}
