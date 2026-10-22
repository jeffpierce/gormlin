import { useId, useRef, useState } from 'react';

async function copyText(text: string) {
	const previous = document.activeElement;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return;
    }
  } catch { /* The embedded page can lack Clipboard permission; use its user gesture. */ }
  const field = document.createElement('textarea');
  field.value = text;
  field.setAttribute('aria-hidden', 'true');
  field.style.cssText = 'position:fixed;left:-10000px;top:0;';
  document.body.appendChild(field);
  try {
    field.select();
    if (!document.execCommand('copy')) throw new Error('This host did not accept the clipboard write.');
  } finally {
    field.remove();
    if (previous instanceof HTMLElement && previous.isConnected) previous.focus({ preventScroll: true });
  }
}

export function CopyDiagnosticButton({ text, label, description }: {
  readonly text: string; readonly label: string; readonly description?: string;
}) {
  const id = useId();
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const copy = async () => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    try { await copyText(text); setMessage('Copied.'); }
    catch (error) { setMessage(error instanceof Error ? `Could not copy: ${error.message}` : 'Could not copy to the clipboard.'); }
    finally { pending.current = false; setBusy(false); }
  };
  return <span className="diagnostics__copy">
    <button type="button" onClick={() => void copy()} aria-busy={busy} aria-label={description ?? label} aria-describedby={id}>{label}</button>
    <span id={id} role="status">{message}</span>
  </span>;
}
