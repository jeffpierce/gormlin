import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { ROUTE_POOLS_CHANGED, type RouteVendorOrder } from '../bridge/routePoolsClient';
import { adminErrorText } from './adminErrorText';
import { vendorName } from './vendorName';

/** Admin > Route pools > Vendor preference: the one ordered vendor list Auto picks by when one account route lists
 * current models of several vendors at one tier (an aggregator offering Haiku, Luna and a Gemini Flash). */
export function RoutePoolsVendorOrder({ client }: { readonly client: HostClient }) {
  const [order, setOrder] = useState<RouteVendorOrder | null>(null);
  const [draft, setDraft] = useState<readonly string[] | null>(null);
  const [busy, setBusy] = useState(false); const [error, setError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const mounted = useRef(false);
  const run = async (work: () => Promise<RouteVendorOrder>, message: string) => {
    setBusy(true); setError(null); setStatus(null);
    try {
      const next = await work();
      if (!mounted.current) return;
      setOrder(next); setDraft(null); if (message) setStatus(message);
      window.dispatchEvent(new Event(ROUTE_POOLS_CHANGED));
    } catch (cause) { if (mounted.current) setError(adminErrorText(cause, 'The vendor preference request failed.')); } finally { if (mounted.current) setBusy(false); }
  };
  useEffect(() => {
    mounted.current = true;
    void run(() => client.routeVendorOrder(), '');
    return () => { mounted.current = false; };
  }, [client]);
  const vendors = draft ?? order?.vendors ?? [];
  const move = (index: number, delta: -1 | 1) => {
    const to = index + delta;
    if (to < 0 || to >= vendors.length) return;
    const next = [...vendors];
    [next[index], next[to]] = [next[to], next[index]];
    setDraft(next);
  };
  const source = order?.source === 'saved' ? 'Saved order.' : 'Default order: your direct accounts’ vendors in the order you added them, then the rest alphabetically.';
  const sourceShort = order?.source === 'saved' ? 'Saved order.' : 'Default order.';
  const explanation = `When one account offers current models of several vendors at the same tier, Auto uses the vendor listed first. ${order ? source : 'Reading…'}`;
  return <article className="routePools__pool" aria-labelledby="route-pools-vendor-heading">
    <header><h3 id="route-pools-vendor-heading">Vendor preference</h3></header>
    <p className="routePools__help" title={explanation}>On a shared tier, Auto uses the first vendor. {order ? sourceShort : 'Reading…'}</p>
    <ol className="routePools__vendors" aria-label="Vendors, most preferred first">{vendors.map((vendor, index) => <li key={vendor}>
      <span>{vendorName(vendor, vendor)}</span>
      <button type="button" disabled={busy || index === 0} onClick={() => move(index, -1)} aria-label={`Move ${vendor} up`}>Move up</button>
      <button type="button" disabled={busy || index === vendors.length - 1} onClick={() => move(index, 1)} aria-label={`Move ${vendor} down`}>Move down</button>
    </li>)}</ol>
    <div className="routePools__actions">
      <span role="status">{status}</span>
      <button type="button" className="routePools__primary" disabled={busy || !draft} onClick={() => draft && void run(() => client.routeVendorOrderSave(draft), 'Saved the vendor preference.')}>Save order</button>
      <button type="button" disabled={busy || order?.source !== 'saved'} onClick={() => void run(() => client.routeVendorOrderSave([]), 'Back to the default order.')}>Use default order</button>
    </div>
    {error && <p className="routePools__error" role="alert"><CodedMessage text={error} /></p>}
  </article>;
}
