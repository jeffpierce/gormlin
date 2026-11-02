import type { AlertEvent } from '../bridge/generated/alerts.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import type { AlertNotice } from './useAlertNotifications';
import './AlertActivity.css';

export interface AlertNotificationBannerProps {
  readonly notice: AlertNotice | null;
  readonly onOpen: (event: AlertEvent) => void;
  readonly onDismiss: () => void;
}

/** A retained-event notification; opening its Board target is the work action. */
export function AlertNotificationBanner({ notice, onOpen, onDismiss }: AlertNotificationBannerProps) {
  if (!notice) return null;
  return (
    <div className="alertNotificationBanner" role="status">
      <StatusIndicator state={notice.state} showWord />
      <span className="alertNotificationBanner__copy">
        <strong>{notice.title}</strong>
        <span>{notice.body}</span>
      </span>
      <button type="button" className="alertNotificationBanner__open" onClick={() => onOpen(notice.event)}>
        {notice.event.policy_park_id ? 'Open Board' : 'Open'}
      </button>
      <button type="button" className="alertNotificationBanner__dismiss" onClick={onDismiss}>
        Dismiss notification
      </button>
    </div>
  );
}
