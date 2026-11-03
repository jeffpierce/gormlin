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

function noticeState(status: ConfigFileStatus): PresentationState {
  switch (status.outcome) {
    case 'applied': return stateFor('applied');
    // The closed vocabulary has no "partly applied"; borrow the warning shape and colour, with the outcome's own word.
    case 'partially_applied': return { ...stateFor('temporarily-degraded'), word: 'partly applied' } as unknown as PresentationState;
    case 'not_applied': return { ...stateFor('failed'), word: 'not applied' } as unknown as PresentationState;
    case 'waiting': return stateFor('pending');
    default: return stateFor('failed');
  }
}

/** Tells the operator what happened to their latest gormlin.json edit, in the shell, without opening Admin. */
export function ConfigFileNotice({ client }: { readonly client: HostClient }) {
  const { notice, dismiss } = useConfigFileNotice(client);
  if (!notice) return null;
  const urgent = notice.outcome === 'rejected' || notice.outcome === 'unreadable' || notice.outcome === 'not_applied';
  return (
    <div className="configFileNotice" role={urgent ? 'alert' : 'status'} data-outcome={notice.outcome}>
      <StatusIndicator state={noticeState(notice)} showWord />
      <span className="configFileNotice__copy">
        <strong>{TITLES[notice.outcome] ?? 'Settings file'}</strong>
        <span>{notice.message}</span>
      </span>
      {notice.skipped.length > 0 && (
        <details className="configFileNotice__details">
          <summary>{notice.skipped.length === 1 ? '1 setting not applied' : `${notice.skipped.length} settings not applied`}</summary>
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
