import { CodedMessage } from '../shell/CodedMessage';
import type { HostClient } from '../bridge/client';
import { defaultBrowserOutcome, defaultBrowserSummary, useDefaultBrowser } from '../browser/useDefaultBrowser';

/** Admin's Browser row: whether Gormlin is the OS's default browser, and the one action that offers to make it so. The OS owns the answer and the final confirmation. */
export function DefaultBrowserRow({ client }: { readonly client: HostClient }) {
  const { state, error, busy, act, refresh } = useDefaultBrowser(client);
  const outcome = state ? defaultBrowserOutcome(state) : '';
  const canChange = state !== null && state.supported && state.registered && !state.is_default;
  return <div className="generalPanel__defaultBrowser" role="group" aria-labelledby="general-default-browser-heading">
    <h4 id="general-default-browser-heading">Default browser</h4>
    {state === null && !error && <p role="status">Asking the system…</p>}
    {state !== null && <p>{defaultBrowserSummary(state)}</p>}
    {outcome && <p role="status" className="generalPanel__defaultBrowserOutcome">{outcome}</p>}
    {error && <p role="alert"><CodedMessage text={error} /></p>}
    <div className="generalPanel__defaultBrowserActions">
      <button type="button" disabled={busy || !canChange} onClick={() => void act('make_default')}>Make Gormlin your default browser</button>
      <button type="button" disabled={busy} onClick={() => void refresh()}>Check again</button>
    </div>
  </div>;
}
