import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { ROUTE_POOLS_CHANGED, type RouteDeciderStatus } from '../bridge/routePoolsClient';
import { subscribeStateTopic } from '../bridge/stateTopic';
import { adminErrorText } from './adminErrorText';

const AUTO_SETUP_HEADING_ID = 'route-pools-auto-heading';
const LANDING_SETTLE_MS = 1500;

/** Where the chat menu's "Set up Auto" button lands: Auto's heading at the top of the Admin page, with keyboard focus.
 * The sections above it finish loading after the page opens and push it down, so for 1.5 s each change of the page's
 * height puts the heading back at the top; after that the page is the reader's to scroll. */
export function landOnAutoSetup(): void {
  const heading = document.getElementById(AUTO_SETUP_HEADING_ID);
  const page = heading?.closest('.adminView__section');
  if (!heading || !page) return;
  const place = () => heading.scrollIntoView({ block: 'start' });
  place();
  heading.focus({ preventScroll: true });
  const observer = new ResizeObserver(place);
  observer.observe(page);
  window.setTimeout(() => observer.disconnect(), LANDING_SETTLE_MS);
}

/** One short line per cause the host reports (routing.Decider* causes); the host's full sentence is the tooltip. */
const causeLine: Readonly<Record<string, string>> = {
  decider_configuration_unreadable: 'Configuration could not be read.',
  decider_endpoint_refused: 'Ollama tried to leave its configured local endpoint.',
  decider_model_absent: 'Not downloaded yet.',
  decider_digest_mismatch: 'A different version is installed.',
  decider_unreachable: 'Ollama isn’t running on this computer.',
  decider_ollama_not_local: 'Ollama must run on this computer.',
  decider_ollama_too_old: 'Ollama needs an update.',
  decider_status_unreadable: 'Ollama’s model list couldn’t be read.',
  decider_unconfigured: 'Not available in this session.',
};

const sizeText = (bytes: number) => (bytes >= 1_000_000_000 ? `${(bytes / 1e9).toFixed(1)} GB` : `${Math.floor(bytes / 1_000_000)} MB`);

function statusLine(status: RouteDeciderStatus): { readonly line: string; readonly detail: string } {
  const pull = status.pull;
  if (pull?.state === 'running') {
    const done = pull.total_bytes ? ` ${Math.floor(((pull.completed_bytes ?? 0) * 100) / pull.total_bytes)}%` : '';
    return { line: `Downloading…${done}`, detail: `${pull.model} at ${pull.ollama_url} (configuration ${pull.config_revision}): ${pull.status ?? 'starting'}` };
  }
  if (status.ready) return { line: 'Ready.', detail: status.selection_why || `Decision model: ${status.model}.` };
  const failed = pull?.state === 'failed' ? `The last download failed: ${pull.cause ?? 'no cause given'}. ` : '';
  return { line: `${pull?.state === 'failed' ? 'Download failed. ' : ''}${causeLine[status.cause ?? ''] ?? status.message ?? 'Not ready.'}`,
    detail: `${failed}${status.message ?? ''}` };
}

/** Admin > Route pools > Auto: whether Auto's local decision model is ready, and the one place to download it.
 * The chat model menu lists Auto only where it can run, so its setup lives here. While a download runs the status is
 * read every second (the host owns the download's state); otherwise it is read on open and on Check again. */
export function RoutePoolsDecisionModel({ client }: { readonly client: HostClient }) {
  const [status, setStatus] = useState<RouteDeciderStatus | null>(null);
  const [busy, setBusy] = useState(false); const [error, setError] = useState<string | null>(null);
  const mounted = useRef(false);
  const seen = useRef<string | null>(null);
  const accept = (next: RouteDeciderStatus) => {
    if (!mounted.current) return;
    setStatus(next);
    // The chat's model menu reads Auto again when its setup changes state: a download starts or ends, the model becomes ready.
    const state = `${next.ready}:${next.pull?.state ?? ''}`;
    if (seen.current !== null && seen.current !== state) window.dispatchEvent(new Event(ROUTE_POOLS_CHANGED));
    seen.current = state;
  };
  const run = async (work: () => Promise<RouteDeciderStatus>) => {
    setBusy(true); setError(null);
    try { accept(await work()); } catch (cause) { if (mounted.current) setError(adminErrorText(cause, 'Auto’s setup could not be read.')); } finally { if (mounted.current) setBusy(false); }
  };
  useEffect(() => {
    mounted.current = true;
    void run(() => client.routeDeciderStatus());
    return () => { mounted.current = false; };
  }, [client]);
  // The host answers from the status it holds, probes Ollama behind the read and pushes routing.auto when it moves:
  // Check again and a started Ollama show here without a wait on the page.
  useEffect(() => subscribeStateTopic(client, 'routing.auto', () => {
    void client.routeDeciderStatus().then(accept).catch(() => undefined);
  }), [client]);
  const pulling = status?.pull?.state === 'running';
  useEffect(() => {
    if (!pulling) return undefined;
    const timer = setInterval(() => { void client.routeDeciderStatus().then(accept).catch(() => undefined); }, 1000);
    return () => clearInterval(timer);
  }, [client, pulling]);
  const shown = status ? statusLine(status) : { line: 'Checking…', detail: '' };
  const idle = busy || pulling;
  return <article className="routePools__pool" aria-labelledby={AUTO_SETUP_HEADING_ID}>
    <header><h3 id={AUTO_SETUP_HEADING_ID} tabIndex={-1}>Auto</h3></header>
    <p className="routePools__help" title="For each message, a small model on this computer’s Ollama decides how hard the message is, and Auto runs the cheapest model of your account that fits. The message text never leaves this computer for that decision.">Picks a model for each message, using a small local model.</p>
    <div className="routePools__actions">
      <span role="status" title={shown.detail || undefined}>{shown.line}</span>
      {/* aria-disabled, not disabled: a disabled button drops keyboard focus while the download it started is running. */}
      {status?.can_download && <button type="button" className="routePools__primary" aria-disabled={idle}
        onClick={() => { if (!idle) void run(() => client.routePoolPullDecisionModel()); }}>Download ({sizeText(status.download_bytes)})</button>}
      {status && !status.ready && !pulling && <button type="button" aria-disabled={busy}
        onClick={() => { if (!busy) void run(() => client.routeDeciderStatus()); }}>Check again</button>}
    </div>
    {error && <p className="routePools__error" role="alert"><CodedMessage text={error} /></p>}
  </article>;
}
