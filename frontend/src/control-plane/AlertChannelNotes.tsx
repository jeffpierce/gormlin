import type { AlertChannel, AlertChannelCapability } from '../bridge/generated/alerts.gen';

const LABELS: Readonly<Record<AlertChannel, string>> = { in_app: 'In-app', badge: 'Badge', os_toast: 'OS toast', discord: 'Discord' };

// The host's own words for each channel it cannot deliver right now (for
// example macOS notifications turned off in System Settings), under the matrix
// whose toggles read "Unavailable", and for each channel that is on but that
// the OS shows only partly (macOS alert style None: no banner). Nothing renders
// when every channel works normally.
export function AlertChannelNotes({ channels }: { readonly channels?: readonly AlertChannelCapability[] }) {
  const noted = (channels ?? []).filter((item) => (!item.supported || item.degraded) && item.reason);
  if (noted.length === 0) return null;
  return <ul className="alertsCeilings__description" aria-label="Alert channel limits">
    {noted.map((item) => <li key={item.channel}><strong>{LABELS[item.channel] ?? item.channel}:</strong> {item.reason}</li>)}
  </ul>;
}
