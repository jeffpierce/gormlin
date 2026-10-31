import { CRON_SHAPE, type TimingKind } from './heartbeatTiming';

interface Props {
  readonly kind: TimingKind; readonly interval: string; readonly cron: string; readonly disabled: boolean;
  readonly onKind: (k: TimingKind) => void; readonly onInterval: (v: string) => void; readonly onCron: (v: string) => void;
}

export function HeartbeatTimingFields({ kind, interval, cron, disabled, onKind, onInterval, onCron }: Props) {
  return <>
    <label>Timing<select value={kind} disabled={disabled} onChange={(e) => onKind(e.target.value as TimingKind)}>
      <option value="interval">Repeat every N minutes (heartbeat)</option>
      <option value="cron">Cron expression (local time)</option>
    </select></label>
    {kind === 'interval'
      ? <label>Interval in minutes<input type="number" min="0.5" max="525600" step="0.5" value={interval} disabled={disabled} onChange={(e) => onInterval(e.target.value)} /></label>
      : <label>Cron expression<input type="text" value={cron} disabled={disabled} onChange={(e) => onCron(e.target.value)} placeholder="30 9 * * 1-5" />
        <small className="heartbeat__help">{CRON_SHAPE}.</small></label>}
  </>;
}
