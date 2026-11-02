import { useEffect, useState } from 'react';
import { providerRouteWait } from '../bridge/providerRouteWait';
import type { ActiveWorkItem } from '../bridge/generated/globalWork.gen';
import { providerWaitText } from './providerWaitText';
import './ProviderWaitNotice.css';

/** Pace waits shorter than this are ordinary spacing and not worth a notice. */
const paceNoticeMs = 2_000;

/** Live notice for this conversation's operations held by a provider-route
 * cooldown (or a long account queue): the cause the provider reported, the
 * source of the wait and a countdown to the host's current resume time. */
export function ProviderWaitNotice({ operations, routeName }: {
  readonly operations: readonly ActiveWorkItem[] | undefined;
  readonly routeName: (accountId: string, routeId: string) => string | undefined;
}) {
  const [now, setNow] = useState(() => Date.now());
  const waits = (operations ?? []).flatMap((operation) => {
    const wait = operation.state === 'running' ? providerRouteWait(operation.provider_wait) : undefined;
    if (!wait) return [];
    if (wait.reason === 'account_pace' && Date.parse(wait.until) - Date.parse(wait.waiting_since) < paceNoticeMs) return [];
    return [{ operationId: operation.operation_id, wait }];
  });
  const active = waits.length > 0;
  useEffect(() => {
    if (!active) return undefined;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
  if (!active) return null;
  return <>{waits.map(({ operationId, wait }) => {
    const text = providerWaitText(wait, routeName(wait.account_id, wait.route_instance_id), now);
    return <div key={operationId} className="providerWaitNotice" data-operation-id={operationId}
      data-wait-reason={wait.reason} role="status">
      <span aria-hidden="true">{text.headline}</span>
      <span className="providerWaitNotice__sr">{text.spoken}</span>
      <span className="providerWaitNotice__detail">{text.detail}</span>
    </div>;
  })}</>;
}
