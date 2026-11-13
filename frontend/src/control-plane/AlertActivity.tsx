import type { AlertEvent, AlertsView } from '../bridge/generated/alerts.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { alertDetails, alertPresentation } from './alertPresentation';
import type { ActivationNotice } from './alertActivation';
import { ALERT_DESTINATION_LABEL, alertDestination } from './alertDestination';
import './AlertActivity.css';

export interface AlertActivityProps {
  readonly view: AlertsView | null;
  readonly loading?: boolean;
  readonly stale?: boolean;
  readonly error?: string | null;
  /** The state of a clicked OS notification whose target moved before it was opened. */
  readonly activation?: ActivationNotice | null;
  readonly onOpenEvent: (event: AlertEvent) => void;
}

/**
 * A clicked notification whose target is no longer the one it named. The state
 * is the glyph and its word; the sentence says which event and what happened to
 * it, and the exact coordinates the notification carried stay in the title.
 */
function ActivationRow({ activation }: { readonly activation: ActivationNotice }) {
  return <p className="alertActivity__state" role="status" data-activation-sequence={activation.sequence}>
    <StatusIndicator state={activation.state} /> <span title={activation.identity}>{activation.sentence}</span>
  </p>;
}

function observedTime(value: string): string {
  const parsed = Date.parse(value);
  return Number.isNaN(parsed) ? 'Event time unavailable' : new Date(parsed).toLocaleString();
}

function inAppEvents(view: AlertsView): readonly AlertEvent[] {
  const enabled = new Set(view.preferences.filter((item) => item.channel === 'in_app' && item.enabled).map((item) => item.event_kind));
  return view.events.filter((event) => enabled.has(event.event_kind) || event.discord_delivery !== undefined);
}

function discordReceiptLabel(state: NonNullable<AlertEvent['discord_delivery']>['state']): string {
  switch (state) {
    case 'pending': return 'Pending on the pinned Discord destination';
    case 'sending': return 'Discord delivery is in progress';
    case 'delivered': return 'Delivered to Discord';
    case 'failed': return 'Discord rejected delivery';
    case 'interrupted': return 'Discord delivery was interrupted before its result was observed';
    case 'skipped_startup': return 'Retained before Discord delivery started';
    case 'skipped_disabled': return 'Discord delivery was disabled for this event';
  }
}

export function AlertActivity({ view, loading = false, stale = false, error = null, activation = null, onOpenEvent }: AlertActivityProps) {
  if (loading && !view) {
    return <section className="alertsCeilings__block alertActivity" aria-labelledby="alert-activity-heading"><div className="alertsCeilings__sectionTitle"><h2 id="alert-activity-heading" tabIndex={-1}>Operator notifications</h2></div><p className="alertActivity__state"><StatusIndicator state={stateFor('loading')} /> Reading retained notifications…</p></section>;
  }
  if (!view) {
    return <section className="alertsCeilings__block alertActivity" aria-labelledby="alert-activity-heading"><div className="alertsCeilings__sectionTitle"><h2 id="alert-activity-heading" tabIndex={-1}>Operator notifications</h2></div><p className="alertActivity__state"><StatusIndicator state={stateFor(error ? 'failed' : 'no-data')} /> {error ?? 'No alert snapshot has been observed.'}</p></section>;
  }
  const events = inAppEvents(view);
  return (
    <section className="alertsCeilings__block alertActivity" aria-labelledby="alert-activity-heading">
      <header className="alertActivity__header"><div><div className="alertsCeilings__sectionTitle"><h2 id="alert-activity-heading" tabIndex={-1}>Operator notifications</h2></div><p>Retained notifications observed from the host.</p></div>{stale && <StatusIndicator state={stateFor('stale')} />}</header>
      {error && <p className="alertActivity__state"><StatusIndicator state={stateFor('stale')} /> {error}</p>}
      {activation && <ActivationRow activation={activation} />}
      {events.length === 0 ? <p className="alertActivity__empty">No retained in-app notifications are observed.</p> : <div className="alertActivity__cards">{events.map((event) => {
        const presentation = alertPresentation(event);
        const destination = alertDestination(event);
        const inApp = view.preferences.some((item) => item.event_kind === event.event_kind && item.channel === 'in_app' && item.enabled);
        return <article key={event.id} className="alertActivity__item"><span className="alertActivity__label">{inApp ? 'IN-APP NOTIFICATION' : 'DISCORD NOTIFICATION'}</span><div className="alertActivity__card" data-event-id={event.id}>
          <header className="alertActivity__cardHeader"><span>Gormlin</span><time dateTime={event.observed_at || undefined}>{observedTime(event.observed_at)}</time></header>
          <div className="alertActivity__title"><StatusIndicator state={presentation.state} showWord={false} /><h3>{presentation.title}</h3></div>
          <p>{presentation.body}</p>
          {event.discord_delivery && <p className="alertActivity__discordReceipt" role="status">Discord · {discordReceiptLabel(event.discord_delivery.state)}{event.discord_delivery.reason ? ` · ${event.discord_delivery.reason}` : ''}</p>}
          {alertDetails(event) && <details className="alertActivity__details"><summary>Observed details</summary><p>{alertDetails(event)}</p></details>}
          {/* An event whose only destination is this list has no open control. */}
          {destination !== 'notifications' && <div className="alertActivity__actions"><button type="button" onClick={() => onOpenEvent(event)}>{ALERT_DESTINATION_LABEL[destination]}</button></div>}
        </div></article>;
      })}</div>}
    </section>
  );
}
