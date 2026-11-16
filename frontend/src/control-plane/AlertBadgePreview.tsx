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
  const labelTone = stopped ? 'is-stop' : waiting ? 'is-hold' : undefined;
  return <section className="alertsCeilings__block" aria-labelledby="alerts-badge-heading">
    <div className="alertsCeilings__sectionTitle"><h2 id="alerts-badge-heading">The badge</h2></div>
    <div className="alertsCeilings__badgePreview">
      <div className="alertsCeilings__badgeExample">
        <div className="alertsCeilings__badgeIcon" role="img" aria-label={`Gormlin: ${accessible}`}>
          <img src={raccoon} alt="" />
          {text && <span aria-hidden="true" className={`alertsCeilings__badge ${stopped ? 'is-ceiling' : ''} ${!known ? 'is-unknown' : ''}`}>{text}</span>}
        </div>
        <strong className={labelTone}>{label}</strong>
        {(capability?.supported !== true || !known) && <span>{badge?.reason || capability?.reason || 'Badge availability has not been observed.'}</span>}
      </div>
    </div>
  </section>;
}
