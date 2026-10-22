import '../primitives/target-size/target-size.css';
import './TranscriptLocalNotice.css';

export function TranscriptLocalNotice({ message, action, onAction, busy = false }: {
  readonly message: string;
  readonly action?: string;
  readonly onAction?: () => void;
  readonly busy?: boolean;
}) {
  return <div className="transcriptLocalNotice" role="alert">
    <span>{message}</span>
    {action && onAction && <button type="button" className="target-size" disabled={busy} onClick={onAction}>{action}</button>}
  </div>;
}
