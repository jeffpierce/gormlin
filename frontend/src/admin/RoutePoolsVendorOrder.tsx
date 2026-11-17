import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { ROUTE_POOLS_CHANGED, type RouteVendorOrder } from '../bridge/routePoolsClient';
import { createPushedReadController, ReadInvalidated, type PushedReadController } from '../bridge/stateTopic';
import type { RecoveryContext } from '../bridge/reconnectController';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import { adminErrorText } from './adminErrorText';
import { vendorName } from './vendorName';

const sameOrder = (a: RouteVendorOrder | null, b: RouteVendorOrder | null) =>
  a?.source === b?.source && JSON.stringify(a?.vendors) === JSON.stringify(b?.vendors);

/** Recovery observes the effective order; only an explicit command may clear its submitted draft. */
export function RoutePoolsVendorOrder({ client, visible = true }: {
  readonly client: HostClient; readonly visible?: boolean;
}) {
  const [order, setOrder] = useState<RouteVendorOrder | null>(null);
  const [draft, setDraft] = useState<readonly string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ text: string; cause: unknown } | null>(null);
  const [readError, setReadError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const controller = useRef<PushedReadController | null>(null);
  const current = useRef({ client, visible });
  current.current = { client, visible };
  const observed = useRef<RouteVendorOrder | null>(null);
  const edit = useRef<readonly string[] | null>(null);
  const base = useRef<RouteVendorOrder | null>(null);
  const edits = useRef(0);
  const pending = useRef<object | null>(null);
  const latestCommand = useRef<object | null>(null);
  const generation = useRef(0);

  useLayoutEffect(() => {
    const owner = createPushedReadController(client, 'config', async guard => {
      try {
        const next = await client.routeVendorOrder();
        guard.check();
        observed.current = next;
        if (!edit.current && !pending.current) base.current = next;
        setOrder(previous => guard.isCurrent() ? next : previous);
        setReadError(previous => guard.isCurrent() ? null : previous);
        console.info('admin.route-pools.vendor-order.read', {
          reader: 'admin.route-pools.vendor-order', epoch: guard.epoch, cause: 'read-complete',
        });
      } catch (cause) {
        if (guard.isCurrent()) {
          setReadError(previous => guard.isCurrent()
            ? adminErrorText(cause, 'The vendor preference could not be read.') : previous);
          console.warn('admin.route-pools.vendor-order.read_failed', {
            reader: 'admin.route-pools.vendor-order', epoch: guard.epoch, cause: 'required-read-failed',
          });
        }
        throw cause;
      }
    }, { initialRead: false, isCurrent: () => current.current.client === client && current.current.visible });
    controller.current = owner;
    return () => {
      generation.current++;
      owner.dispose();
      if (controller.current === owner) controller.current = null;
    };
  }, [client]);
  const refresh = useCallback((_epoch: number, context: RecoveryContext) =>
    controller.current?.refresh(context) ?? Promise.reject(new ReadInvalidated()), []);
  const invalidate = useCallback(() => {
    generation.current++;
    controller.current?.invalidate();
  }, []);
  usePaneRecoveryReader({ id: 'admin.route-pools.vendor-order', refresh, invalidate, visible });
  useLayoutEffect(() => {
    if (!visible) invalidate();
    else void controller.current?.refresh().catch(() => undefined);
  }, [client, visible, invalidate]);

  const save = async (value: readonly string[], message: string) => {
    if (pending.current || !visible) return;
    const owner = controller.current;
    if (!owner) return;
    const command = {}, admitted = generation.current, submittedEdit = edits.current;
    const isCurrent = () => latestCommand.current === command
      && controller.current === owner && current.current.client === client
      && current.current.visible && generation.current === admitted;
    const commandCurrent = () => latestCommand.current === command
      && controller.current === owner && current.current.client === client;
    pending.current = command;
    latestCommand.current = command;
    setBusy(true); setError(null); setStatus(null);
    // Fence reads begun before this command; command authority is independent.
    owner.invalidate();
    try {
      const next = await client.routeVendorOrderSave(value);
      setStatus(previous => commandCurrent() ? message : previous);
      if (!isCurrent()) return;
      owner.invalidate(); // Fence reads admitted while the save was in flight.
      observed.current = next;
      setOrder(previous => isCurrent() ? next : previous);
      if (edits.current === submittedEdit) {
        edit.current = null; base.current = next;
        setDraft(previous => isCurrent() && edits.current === submittedEdit ? null : previous);
      }
      window.dispatchEvent(new Event(ROUTE_POOLS_CHANGED));
      // The controller releases recovery context after its drain; no context is stored here.
      try {
        await owner.refresh();
      } catch (cause) {
        if (commandCurrent()) {
          setError(previous => commandCurrent() ? {
            text: `The vendor preference was applied, but its readback failed. ${adminErrorText(cause, 'The current order could not be read.')}`,
            cause,
          } : previous);
          console.warn('admin.route-pools.vendor-order.readback_failed', { cause: 'confirmed-save-readback-failed' });
        }
      }
    } catch (cause) {
      if (commandCurrent()) {
        setError(previous => commandCurrent() ? {
          text: adminErrorText(cause, 'The vendor preference request could not be confirmed.'), cause,
        } : previous);
        console.warn('admin.route-pools.vendor-order.command_failed', { cause: 'save-failed' });
      }
    } finally {
      if (pending.current === command) {
        pending.current = null;
        // Settlement must not depend on visibility or recovery generation.
        setBusy(previous => pending.current === null ? false : previous);
      }
    }
  };
  const vendors = draft ?? order?.vendors ?? [];
  const conflict = draft !== null && !sameOrder(base.current, order);
  const move = (index: number, delta: -1 | 1) => {
    const to = index + delta;
    if (!visible || to < 0 || to >= vendors.length) return;
    const next = [...vendors];
    [next[index], next[to]] = [next[to], next[index]];
    if (edit.current === null) base.current = observed.current;
    edits.current++;
    edit.current = next;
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
      <button type="button" disabled={!visible || busy || index === 0} onClick={() => move(index, -1)} aria-label={`Move ${vendor} up`}>Move up</button>
      <button type="button" disabled={!visible || busy || index === vendors.length - 1} onClick={() => move(index, 1)} aria-label={`Move ${vendor} down`}>Move down</button>
    </li>)}</ol>
    <div className="routePools__actions">
      <span role="status">{status}</span>
      <button type="button" className="routePools__primary" disabled={!visible || busy || !draft} onClick={() => draft && void save(draft, 'Saved the vendor preference.')}>Save order</button>
      <button type="button" disabled={!visible || busy || order?.source !== 'saved'} onClick={() => void save([], 'Back to the default order.')}>Use default order</button>
    </div>
    {conflict && <p className="routePools__error" role="alert">The vendor preference changed while you were editing. Your draft is preserved; saving replaces the current order.</p>}
    {readError && <p className="routePools__error" role="alert"><CodedMessage text={readError} /></p>}
    {error && <p className="routePools__error" role="alert"><CodedMessage text={error.text} /></p>}
  </article>;
}
