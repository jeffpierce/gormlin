import type { HostClient } from '../bridge/client';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type PresentationState } from '../state-vocab';
import { useConfigFileNotice, type ConfigFileStatus } from './configFileStatus';
import './ConfigFileNotice.css';

const TITLES: Readonly<Record<string, string>> = {
  applied: 'Settings file applied',
  partially_applied: 'Settings file partly applied',
  not_applied: 'Settings file not applied',
  rejected: 'Settings file rejected',
  unreadable: 'Settings file unreadable',
  waiting: 'Settings file waiting',
  current: 'Settings file has ignored keys',
};

const CONSUMER_EFFECT_FAILED = 'consumer_effect_failed';

function noticeState(status: ConfigFileStatus): PresentationState {
  switch (status.outcome) {
    case 'applied': return stateFor('applied');
    case 'partially_applied': return stateFor('partly-applied');
    case 'not_applied': return stateFor('not-applied');
    case 'waiting': return stateFor('pending');
    default: return stateFor('failed');
  }
}

/** Tells the operator what happened to their latest gormlin.json edit, in the shell, without opening Admin. */
export function ConfigFileNotice({ client }: { readonly client: HostClient }) {
  const { notice, dismiss } = useConfigFileNotice(client);
  if (!notice) return null;
  const consumerEffectFailed = notice.skipped.some((issue) => issue.cause === CONSUMER_EFFECT_FAILED);
  const urgent = consumerEffectFailed || notice.outcome === 'rejected' || notice.outcome === 'unreadable' || notice.outcome === 'not_applied';
  const title = consumerEffectFailed
    ? notice.applied_keys.length > 0 ? 'Settings saved, effect needs attention' : 'Configuration effect needs attention'
    : TITLES[notice.outcome] ?? 'Settings file';
  const issueSummary = consumerEffectFailed
    ? notice.applied_keys.length > 0 ? 'Saved settings need attention' : 'Configuration effect needs attention'
    : notice.skipped.length === 1 ? '1 setting not applied' : `${notice.skipped.length} settings not applied`;
  return (
    <div className="configFileNotice" role={urgent ? 'alert' : 'status'} data-outcome={notice.outcome}>
      <StatusIndicator state={noticeState(notice)} showWord />
      <span className="configFileNotice__copy">
        <strong>{title}</strong>
        <span>{notice.message}</span>
      </span>
      {notice.skipped.length > 0 && (
        <details className="configFileNotice__details">
          <summary>{issueSummary}</summary>
          <ul>{notice.skipped.map((issue, index) => (
            <li key={`${issue.key}-${index}`}><code>{issue.key || 'gormlin.json'}</code> {issue.detail}</li>
          ))}</ul>
          {notice.path && <p>File: <code>{notice.path}</code></p>}
        </details>
      )}
      <button type="button" className="configFileNotice__dismiss" onClick={dismiss}>Dismiss</button>
    </div>
  );
}
