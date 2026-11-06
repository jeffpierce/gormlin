import type { ComposerModelOption } from '../shell/composerModelOptionTypes';
import type { RoutePoolMember } from '../bridge/routePoolsClient';
import { sameRouteModelSelection } from '../bridge/routeModelChoiceClient';

const efforts = ['', 'auto', 'low', 'medium', 'high', 'xhigh', 'max'] as const;
const effortText = (value: string) => value === '' ? 'Usual effort (chat, agent, Admin)' : value === 'auto' ? 'Auto (judged per message: low, medium, high or xhigh)' : value;
/** The decision model's levels (internal/routing question.go). */
const levels = ['0 · implement', '1 · reconcile', '2 · join', '3 · plan'] as const;

export function RoutePoolMemberRow({ index, member, options, disabled, onChange, onMove, onRemove }: {
  readonly index: number; readonly member: RoutePoolMember; readonly options: readonly ComposerModelOption[];
  readonly disabled: boolean; readonly onChange: (next: RoutePoolMember) => void;
  readonly onMove: (delta: -1 | 1) => void; readonly onRemove: () => void;
}) {
  const choices = options.filter((option) => option.routeModel && !option.unavailableReason);
  const selected = choices.find((option) => option.routeModel && sameRouteModelSelection(option.routeModel, member.route_model));
  const knownEffort = efforts.includes((member.effort ?? '') as typeof efforts[number]);
  return <div className="routePools__member" role="group" aria-label={`Member ${index + 1}`}>
    <label>Member {index + 1} model
      <select disabled={disabled} value={selected?.key ?? ''} onChange={(event) => {
        const pick = choices.find((option) => option.key === event.target.value);
        if (pick?.routeModel) onChange({ ...member, route_model: pick.routeModel });
      }}>
        {!selected && <option value="">{member.route_model.vendor_model_id ? `${member.route_model.vendor_model_id} (not in the current model list)` : 'Choose a model'}</option>}
        {choices.map((option) => <option key={option.key} value={option.key}>{option.shortname} · {option.label}</option>)}
      </select></label>
    <label>Effort
      <select disabled={disabled} value={member.effort ?? ''} onChange={(event) => onChange({ ...member, effort: event.target.value })}>
        {!knownEffort && <option value={member.effort}>{member.effort}</option>}
        {efforts.map((value) => <option key={value} value={value}>{effortText(value)}</option>)}
      </select></label>
    <label>Level
      <select disabled={disabled} value={member.level ?? ''} onChange={(event) => onChange({ ...member, level: event.target.value === '' ? null : Number(event.target.value) })}>
        {member.level === null && <option value="">Choose a level</option>}
        {levels.map((text, level) => <option key={level} value={level}>{text}</option>)}
      </select></label>
    <div className="routePools__actions">
      <button type="button" disabled={disabled || index === 0} onClick={() => onMove(-1)}>Move up</button>
      <button type="button" onClick={() => onMove(1)} disabled={disabled}>Move down</button>
      <button type="button" disabled={disabled} onClick={onRemove}>Remove member</button>
    </div>
  </div>;
}
