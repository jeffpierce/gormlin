import type { AlertChannel, AlertChannelCapability, AlertEventKind, AlertsView } from '../bridge/generated/alerts.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { AlertChannelNotes } from './AlertChannelNotes';

const EVENTS: readonly { kind: AlertEventKind; label: string }[] = [
  { kind: 'dag:task_holding', label: 'A task parked on a hold' },
  { kind: 'tokens:ceiling_reached', label: 'A cost ceiling was reached' },
  { kind: 'dag:task_failed', label: 'A task failed' },
  { kind: 'dag:completed', label: 'A job finished' },
  { kind: 'tokens:budget', label: 'A conversation reached 80% or 100% of its token budget' },
  { kind: 'agent:notify', label: 'An agent sent you a notice' },
  { kind: 'goal:blocked', label: 'A goal is blocked and waits for you' },
  { kind: 'schedule:run_failed', label: 'A scheduled run did not finish' },
];
const CHANNELS: readonly { key: AlertChannel; label: string }[] = [
  { key: 'in_app', label: 'In-app' }, { key: 'badge', label: 'Badge' }, { key: 'os_toast', label: 'OS toast' }, { key: 'discord', label: 'Discord' },
];
// Why the host offers no switch for a pair: the channel never carries that event.
const NOT_OFFERED: Readonly<Partial<Record<AlertChannel, string>>> = { badge: 'The badge counts only what waits for you.' };

export const prefKey = (kind: AlertEventKind, channel: AlertChannel) => `${kind}/${channel}`;

function ChannelToggle({ label, enabled, supported, busy, onClick }: { readonly label: string; readonly enabled?: boolean; readonly supported?: boolean; readonly busy: boolean; readonly onClick: () => void }) {
  const unavailable = supported === false; const unreported = !unavailable && (enabled === undefined || supported === undefined);
  const state = unavailable ? 'unavailable' : !unreported && enabled ? 'healthy' : 'no-data';
  const word = unavailable ? 'Unavailable' : unreported ? 'Not reported' : enabled ? 'On' : 'Off';
  return <button type="button" className={`alertsCeilings__toggle ${!unreported && !unavailable && enabled ? 'is-on' : ''}`} aria-pressed={unreported || unavailable ? undefined : enabled} aria-label={`${label}: ${word}`} disabled={unavailable || unreported || busy} onClick={onClick}>
    <span aria-hidden="true"><StatusIndicator state={stateFor(state)} showWord={false} inheritColor /></span><span>{word}</span>
  </button>;
}

/**
 * The event/channel switches. The host lists exactly the pairs that have
 * delivery behind them; a pair it does not list gets no switch, so no cell can
 * read On while nothing is sent.
 */
export function AlertEventMatrix({ view, preferences, channels, busy, onToggle }: { readonly view: AlertsView | null; readonly preferences: ReadonlyMap<string, boolean>; readonly channels: ReadonlyMap<AlertChannel, AlertChannelCapability>; readonly busy: boolean; readonly onToggle: (kind: AlertEventKind, channel: AlertChannel) => void }) {
  const offered = (kind: AlertEventKind, channel: AlertChannel) => !view || preferences.has(prefKey(kind, channel));
  return <section className="alertsCeilings__block" aria-labelledby="alerts-matrix-heading">
    <div className="alertsCeilings__sectionTitle"><h2 id="alerts-matrix-heading">Which events reach which channel</h2></div>
    <div className="alertsCeilings__matrix" role="table" tabIndex={0} aria-label="Alert event channel preferences">
      <div className="alertsCeilings__matrixRow alertsCeilings__matrixHead" role="row"><span role="columnheader">Event</span>{CHANNELS.map((channel) => <span key={channel.key} role="columnheader">{channel.label}</span>)}</div>
      {EVENTS.map((event) => <div className="alertsCeilings__matrixRow" role="row" key={event.kind}>
        <span className="alertsCeilings__event" role="rowheader"><strong>{event.label}</strong></span>
        {CHANNELS.map((channel) => {
          const label = `${event.label}: ${channel.label}`;
          return <span role="cell" className="alertsCeilings__channel" key={channel.key}>{offered(event.kind, channel.key)
            ? <ChannelToggle label={label} enabled={view ? preferences.get(prefKey(event.kind, channel.key)) : undefined} supported={view ? channels.get(channel.key)?.supported : undefined} busy={busy} onClick={() => onToggle(event.kind, channel.key)} />
            : <span className="alertsCeilings__notOffered" aria-label={`${label}: does not apply`} title={NOT_OFFERED[channel.key] ?? 'This channel does not carry this event.'}>—</span>}</span>;
        })}
      </div>)}
    </div>
    <div className="alertsCeilings__legend"><span><StatusIndicator state={stateFor('healthy')} showWord={false} inheritColor /><span>On</span></span><span><StatusIndicator state={stateFor('no-data')} showWord={false} inheritColor /><span>Off or not reported</span></span><span><StatusIndicator state={stateFor('unavailable')} showWord={false} inheritColor /><span>Not available on this computer</span></span><span><span className="alertsCeilings__notOffered" aria-hidden="true">—</span><span>Does not apply to that event</span></span></div>
    <AlertChannelNotes channels={view?.channels} />
  </section>;
}
