import { useEffect, useId, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { JobOutputPage } from '../bridge/generated/jobs.gen';
import { JobOutputCoverageReasons } from '../jobs/JobOutputCoverageReasons';
import type { ArtifactPreview } from './useDAGJobsArtifacts';

function outputText(page: JobOutputPage, decoders: Map<string, TextDecoder>): string {
  let text = '';
  for (const part of page.parts) {
    if (part.gap) {
      for (const decoder of decoders.values()) text += decoder.decode();
      decoders.clear();
      text += `\n[output gap: ${part.end - part.start} bytes not retained]\n`;
    } else if (part.data_base64) {
      const source = part.source ?? 'output';
      const decoder = decoders.get(source) ?? new TextDecoder();
      decoders.set(source, decoder);
      const bytes = Uint8Array.from(atob(part.data_base64), (ch) => ch.charCodeAt(0));
      const decoded = decoder.decode(bytes, { stream: true });
      text += source === 'stderr' && decoded ? `[stderr] ${decoded}` : decoded;
    }
  }
  if (!page.has_more) for (const decoder of decoders.values()) text += decoder.decode();
  return text;
}

// The viewer shows one bounded page, never accumulates the source.
export function RunArtifactPreview({ client, preview, onClose }: {
  readonly client: HostClient; readonly preview: ArtifactPreview; readonly onClose: () => void;
}) {
  const title = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const mounted = useRef(false);
  const pending = useRef(false);
  const [receipt, setReceipt] = useState(preview.receipt);
  const [decoded, setDecoded] = useState(() => {
    const decoders = new Map<string, TextDecoder>();
    return { text: preview.receipt.output_page ? outputText(preview.receipt.output_page, decoders) : '', decoders };
  });
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    mounted.current = true;
    heading.current?.focus();
    return () => { mounted.current = false; };
  }, []);
  const transcript = receipt.transcript_page;
  const output = receipt.output_page;
  const deleted = receipt.state === 'deleted';
  const next = async () => {
    if (pending.current || deleted || (!output?.has_more && !transcript?.has_more)) return;
    pending.current = true;
    setBusy(true);
    setError('');
    try {
      const result = await client.openRunArtifact({ ...preview.command, command_id: crypto.randomUUID(),
        ...(output ? { output_cursor: output.next_cursor } : { transcript_offset: transcript!.next_offset }) });
      if (!mounted.current) return;
      if (result.state === 'deleted') {
        setReceipt(result);
        setDecoded({ text: '', decoders: new Map() });
      } else if (result.output_page || result.transcript_page) {
        if (result.output_page) setDecoded({ text: outputText(result.output_page, decoded.decoders), decoders: decoded.decoders });
        setReceipt(result);
      } else setError(result.error_message ?? 'The next evidence page could not be read.');
    } catch {
      if (mounted.current) setError('The next evidence page could not be read.');
    } finally {
      pending.current = false;
      if (mounted.current) setBusy(false);
    }
  };
  const content = transcript?.text ?? decoded.text;
  return <section className="dagArtifacts__preview" aria-labelledby={title} aria-busy={busy || undefined}>
    <h3 id={title} ref={heading} tabIndex={-1}>{preview.receipt.output_page ? 'Retained command output' : 'Evidence preview'}</h3>
    <button type="button" className="target-size" onClick={onClose}>Close evidence</button>
    {deleted ? <p role="status">The original evidence source was deleted.</p> : <>
      {transcript && <p>Showing the original transcript. It may include turns after this run ended.</p>}
      {error && <p role="alert">{error}</p>}
      {busy && <p role="status">Reading evidence…</p>}
      {content ? <pre key={transcript?.next_offset ?? output?.next_cursor} tabIndex={0} aria-label="Evidence page">{content}</pre> : <p>No text in this page.</p>}
      {(output?.redacted_bytes ?? 0) > 0 && <p>Credential-shaped output was masked in this page.</p>}
      {output?.redaction_context_incomplete && <p>Gaps may prevent complete credential masking.</p>}
      <JobOutputCoverageReasons reasons={output?.coverage.loss_reasons ?? []} />
      {(transcript?.has_more || output?.has_more) && <button type="button" className="target-size" disabled={busy} onClick={() => void next()}>Next evidence page</button>}
    </>}
  </section>;
}
