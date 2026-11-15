import type { AlertBadgeObservation, AlertChannelCapability } from '../bridge/generated/alerts.gen';
import raccoon from '../assets/raccoon.svg';

export function AlertBadgePreview({ badge, capability, stale }: {
  readonly badge?: AlertBadgeObservation; readonly capability?: AlertChannelCapability; readonly stale: boolean;
}) {
  const known = badge?.observed === true && !stale;
  const stopped = known && badge.ceiling_stopped;
  const waiting = known && badge.waiting_count > 0;
  const text = !known ? '?' : stopped ? '!' : waiting ? String(badge.waiting_count) : '';
  const label = !known ? 'Waiting state unavailable' : stopped ? 'Dispatch stopped' : waiting ? 'Waiting for your ruling' : 'Nothing waiting';
  const accessible = waiting && !stopped ? `${badge.waiting_count} things waiting on you` : label;
  return <section className="alertsCeilings__block" aria-labelledby="alerts-badge-heading">
    <div className="alertsCeilings__sectionTitle"><h2 id="alerts-badge-heading">The badge</h2></div>
    <p className="alertsCeilings__description">How many things are waiting on you. Running agents are the normal state and don’t add to the badge.</p>
    <div className="alertsCeilings__badgePreview">
      <div className="alertsCeilings__badgeExample">
        <div className="alertsCeilings__badgeIcon" role="img" aria-label={`Gormlin: ${accessible}`}>
          <img src={raccoon} alt="" />
          {text && <span aria-hidden="true" className={`alertsCeilings__badge ${stopped ? 'is-ceiling' : ''} ${!known ? 'is-unknown' : ''}`}>{text}</span>}
        </div>
        <strong>{label}</strong>
        <span>{badge?.reason ? `${badge.reason} ` : ''}{capability?.reason || (capability?.supported ? 'This channel supports badges; the settings below decide which alerts show one.' : 'Badge availability has not been observed.')}</span>
      </div>
    </div>
  </section>;
}
