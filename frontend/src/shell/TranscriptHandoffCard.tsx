import { TranscriptMarkdown } from './TranscriptMarkdown';

const FRAMING = 'Controlled-compaction handoff.';
const DETAILS = '## Technical details';

interface Provenance { readonly kind?: string; readonly producer_kind?: string }

/** The successor's first entry, written by the host at /compact. */
export const isRolloverHandoff = (provenance: Provenance | undefined): boolean =>
  provenance?.kind === 'automated' && provenance.producer_kind === 'context.rollover';

/** Display projection only: narrative first, orientation after the details heading, framing line dropped. */
export function splitHandoff(text: string): { readonly narrative: string; readonly details: string } {
  const at = text.indexOf(`\n${DETAILS}`);
  let narrative = at < 0 ? text : text.slice(0, at);
  const details = at < 0 ? '' : text.slice(at + 1 + DETAILS.length).trim();
  if (narrative.startsWith(FRAMING)) narrative = narrative.slice(narrative.indexOf('\n') + 1);
  return { narrative: narrative.trim(), details };
}

export function TranscriptHandoffCard({ text, createdAt, onOpenLink }: { text: string; createdAt?: string; onOpenLink?: (url: string) => void }) {
  const { narrative, details } = splitHandoff(text);
  const when = createdAt && Number.isFinite(Date.parse(createdAt)) ? new Date(createdAt).toLocaleString() : '';
  return <section className="gormlinTranscript__handoff" aria-label="Continued conversation">
    <strong className="gormlinTranscript__handoffHeader">{when ? `Continued from the conversation compacted at ${when}` : 'Continued from a compacted conversation'}</strong>
    <TranscriptMarkdown text={narrative} onOpenLink={onOpenLink} />
    {details !== '' && <details className="gormlinTranscript__handoffDetails"><summary>Technical details</summary><pre>{details}</pre></details>}
  </section>;
}
