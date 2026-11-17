import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { ROUTE_POOLS_CHANGED, type RouteDeciderStatus } from '../bridge/routePoolsClient';
import { createPushedReadController, ReadInvalidated, type PushedReadController } from '../bridge/stateTopic';
import type { RecoveryContext } from '../bridge/reconnectController';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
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
 * The chat model menu lists Auto only where it can run, so its setup lives here. The status is read on open, on Check
 * again and on each routing.auto push: the host pushes a status change, a download's start and end, and the running
 * download's progress (a few times a second, scoped by the download's id). */
export function RoutePoolsDecisionModel({ client, visible = true }: {
  readonly client: HostClient; readonly visible?: boolean;
}) {
  const [status, setStatus] = useState<RouteDeciderStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [readError, setReadError] = useState<string | null>(null);
  const [commandError, setCommandError] = useState<string | null>(null);
  const mounted = useRef(false);
  const current = useRef({ client, visible });
  current.current = { client, visible };
  const owner = useRef<PushedReadController | null>(null);
  const generation = useRef(0);
  const command = useRef(0);
  const seen = useRef<string | null>(null);
  const accept = useCallback((next: RouteDeciderStatus, isCurrent: () => boolean) => {
    if (!isCurrent()) return;
    setStatus(previous => isCurrent() ? next : previous);
    const state = `${next.ready}:${next.pull?.state ?? ''}`;
    if (seen.current !== null && seen.current !== state) window.dispatchEvent(new Event(ROUTE_POOLS_CHANGED));
    seen.current = state;
  }, []);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  useLayoutEffect(() => {
    let live = true;
    const isCurrent = () => live && current.current.client === client && current.current.visible;
    const controller = createPushedReadController(client, 'routing.auto', async guard => {
      try {
        const next = await client.routeDeciderStatus();
        guard.check();
        accept(next, guard.isCurrent);
        setReadError(previous => guard.isCurrent() ? null : previous);
      } catch (cause) {
        if (guard.isCurrent()) {
          setReadError(previous => guard.isCurrent()
            ? adminErrorText(cause, 'Auto’s setup could not be read.') : previous);
          console.warn('host.pane.reader_failed', { reader: 'admin.route-pools.decision-model',
            epoch: guard.epoch, cause: 'status-read-failed' });
        }
        throw cause;
      }
    }, { isCurrent, initialRead: false });
    owner.current = controller;
    if (visible) void controller.refresh().catch(() => undefined);
    return () => {
      live = false; generation.current++; controller.dispose();
      if (owner.current === controller) owner.current = null;
    };
  }, [client, visible, accept]);
  const invalidate = useCallback(() => {
    generation.current++;
    owner.current?.invalidate();
  }, []);
  const refresh = useCallback(async (epoch: number, context: RecoveryContext) => {
    if (epoch !== context.epoch || !owner.current) throw new ReadInvalidated();
    await owner.current.refresh(context);
  }, []);
  usePaneRecoveryReader({ id: 'admin.route-pools.decision-model', refresh, invalidate, visible });
  const checkAgain = () => { void owner.current?.refresh().catch(() => undefined); };
  // Command lifetime is independent of read invalidation and visibility. Never replay it.
  const download = async () => {
    const ticket = ++command.current, admitted = generation.current;
    const isCommand = () => mounted.current && ticket === command.current;
    const isCurrent = () => isCommand() && current.current.client === client
      && current.current.visible && generation.current === admitted;
    setBusy(true); setCommandError(null);
    try {
      const next = await client.routePoolPullDecisionModel();
      accept(next, isCurrent);
    } catch (cause) {
      if (isCommand()) setCommandError(previous => isCommand()
        ? adminErrorText(cause, 'Auto’s download could not be started.') : previous);
    } finally {
      if (isCommand()) setBusy(previous => isCommand() ? false : previous);
    }
  };
  const error = commandError || readError;
  const pulling = status?.pull?.state === 'running';
  const shown = status ? statusLine(status) : { line: 'Checking…', detail: '' };
  const idle = busy || pulling;
  return <article className="routePools__pool" aria-labelledby={AUTO_SETUP_HEADING_ID}>
    <header><h3 id={AUTO_SETUP_HEADING_ID} tabIndex={-1}>Auto</h3></header>
    <p className="routePools__help" title="For each message, a small model on this computer’s Ollama decides how hard the message is, and Auto runs the cheapest model of your account that fits. The message text never leaves this computer for that decision.">Picks a model for each message, using a small local model.</p>
    <div className="routePools__actions">
      <span role="status" title={shown.detail || undefined}>{shown.line}</span>
      {/* aria-disabled, not disabled: a disabled button drops keyboard focus while the download it started is running. */}
      {status?.can_download && <button type="button" className="routePools__primary" aria-disabled={idle}
        onClick={() => { if (!idle) void download(); }}>Download ({sizeText(status.download_bytes)})</button>}
      {status && !status.ready && !pulling && <button type="button" aria-disabled={busy}
        onClick={() => { if (!busy) checkAgain(); }}>Check again</button>}
    </div>
    {error && <p className="routePools__error" role="alert"><CodedMessage text={error} /></p>}
  </article>;
}
