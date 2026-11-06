import '../primitives/target-size/target-size.css';
import './TranscriptLocalNotice.css';

/** error is the default; a success or info notice declares its own kind and gets its own look and a polite role. */
export type TranscriptNoticeKind = 'error' | 'success' | 'info';

export function TranscriptLocalNotice({ message, action, onAction, busy = false, kind = 'error' }: {
  readonly message: string;
  readonly action?: string;
  readonly onAction?: () => void;
  readonly busy?: boolean;
  readonly kind?: TranscriptNoticeKind;
}) {
  return <div className={`transcriptLocalNotice transcriptLocalNotice--${kind}`} role={kind === 'error' ? 'alert' : 'status'}>
    <span>{message}</span>
    {action && onAction && <button type="button" className="target-size" disabled={busy} onClick={onAction}>{action}</button>}
  </div>;
}
