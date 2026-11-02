import { useCallback, useEffect, useRef, useState } from 'react';
import { useWebMCP } from '../browser/useWebMCPState';
import { webmcpFailure } from '../bridge/webmcpClient';
import type { WebMCPInteractionAnswer } from '../bridge/generated/webmcp.gen';
import './WebMCPInteractionNotice.css';

/**
 * A page is waiting for the operator in the Browser (requestUserInteraction). The banner
 * never takes focus: Show browser moves the stage, Decline rejects the page's promise.
 */
export function WebMCPInteractionNotice({ onShowBrowser }: { readonly onShowBrowser: () => void }) {
  const view = useWebMCP();
  const interactions = view?.state?.interactions ?? [];
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // One command id per interaction so a retried Decline is the same command.
  const commands = useRef(new Map<string, string>());
  useEffect(() => {
    const open = new Set(interactions.map((item) => item.interaction_id));
    for (const id of commands.current.keys()) if (!open.has(id)) commands.current.delete(id);
    if (open.size === 0) setError(null);
  }, [interactions]);

  const decline = useCallback(async (interactionId: string) => {
    if (!view || busy) return;
    const commandId = commands.current.get(interactionId) ?? crypto.randomUUID();
    commands.current.set(interactionId, commandId);
    const answer: WebMCPInteractionAnswer = { interaction_id: interactionId, command_id: commandId, decision: 'decline' };
    setBusy(interactionId); setError(null);
    try { await view.client.answerWebMCPInteraction(answer); }
    catch (cause) { setError(webmcpFailure(cause).text); }
    finally { setBusy(null); await view.refresh(); }
  }, [busy, view]);

  if (interactions.length === 0) return null;
  return <section className="webmcpNotice" role="alert" aria-label="A site needs you in the Browser">
    {interactions.map((item) => <div key={item.interaction_id} className="webmcpNotice__row">
      <span className="webmcpNotice__text"><code>{item.origin || '(no origin)'}</code> needs you in the Browser (tool <code>{item.tool}</code>)</span>
      <button type="button" onClick={onShowBrowser}>Show browser</button>
      <button type="button" disabled={busy !== null} onClick={() => void decline(item.interaction_id)}>Decline</button>
    </div>)}
    {error && <p className="webmcpNotice__error">{error}</p>}
  </section>;
}
