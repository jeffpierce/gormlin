import { useEffect, useMemo, useRef, useState } from 'react';
import { SchemaPolicyParkRule, type MoneyLimitRule, type PolicyParkAction, type PolicyParkRuleRequest, type PolicyParkView, type RequestLimitRule, type TimeLimitRule } from '../bridge/generated/policyPark.gen';
import { compareMoneyDecimals, isFiniteMoneyDecimal } from '../bridge/moneyDecimal';
import type { PolicyParkController } from './usePolicyParks';
import { RowMenuName, useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import { parkMenu } from './runRowMenu';
import { copyFromRowMenu, openFromRowMenu } from './rowMenuActions';
import './PolicyParkCard.css';

type Candidate = { readonly label: string } & (
  { readonly kind: 'count'; readonly current: number; readonly rule: RequestLimitRule }
  | { readonly kind: 'time'; readonly current: number; readonly rule: TimeLimitRule }
  | { readonly kind: 'money'; readonly current: string; readonly rule: MoneyLimitRule }
);
type RaisePatch = NonNullable<PolicyParkRuleRequest['raise']>;
/** A money ceiling held this request because its model has no price, not because the limit was reached: raising the limit cannot release it. */
const unpricedModel = (park: PolicyParkView): string | undefined =>
  park.money_policy?.outcome === 'held' && park.money_policy.reason === 'model_price_unavailable' ? park.money_policy.rule?.scope.vendor_model_id || 'This model' : undefined;
const candidatesFor = (park: PolicyParkView): Candidate[] => [
  ...(park.request_policy?.outcome === 'held' && park.request_policy.rule?.enabled ? [{ label: 'Request count', current: park.request_policy.rule.request_limit, kind: 'count' as const, rule: park.request_policy.rule }] : []),
  ...(park.time_policy?.outcome === 'held' && park.time_policy.rule?.enabled ? [{ label: 'Elapsed time', current: park.time_policy.rule.limit_milliseconds, kind: 'time' as const, rule: park.time_policy.rule }] : []),
  ...(park.money_policy?.outcome === 'held' && park.money_policy.rule?.enabled && unpricedModel(park) === undefined ? [{ label: `Estimated API cost · ${park.money_policy.rule.currency}`, current: park.money_policy.rule.limit_amount, kind: 'money' as const, rule: park.money_policy.rule }] : []),
];
const commandFor = (park: PolicyParkView, action: PolicyParkAction, raise?: RaisePatch): PolicyParkRuleRequest => ({
  schema_version: SchemaPolicyParkRule, command_id: crypto.randomUUID(), park_id: park.park_id, action,
  ...(raise ? { raise } : {}),
});
const stateLabel = (state: string): string => ({ parked: 'Parked', ready: 'Ready', resuming: 'Resuming', cancel_requested: 'Cancel requested' }[state] ?? state.replace(/_/g, ' '));
const windowLabel = (start: string, end: string): string => {
  const date = (value: string) => {
    const parsed = new Date(value);
    return Number.isNaN(parsed.getTime()) ? 'UTC window' : new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: 'UTC' }).format(parsed);
  };
  return `${date(start)}–${date(end)} UTC`;
};
const canRule = (state: string): boolean => state === 'parked';
const canCancel = (state: string): boolean => state === 'parked' || state === 'ready';

const inputValue = (item: Candidate): string => String(item.kind === 'time' ? item.current / 1000 : item.current);

function raiseEdit(item: Candidate, value: string): RaisePatch | 'invalid' | null {
  if (value === inputValue(item)) return null;
  if (item.kind === 'money') {
    if (!isFiniteMoneyDecimal(value) || !isFiniteMoneyDecimal(item.current)) return 'invalid';
    const order = compareMoneyDecimals(value, item.current);
    if (order === 0) return null;
    return order > 0 ? { money_limit: { ...item.rule, limit_amount: value } } : 'invalid';
  }
  const number = Number(value);
  if (value.trim() === '' || !Number.isFinite(number)) return 'invalid';
  if (item.kind === 'count') {
    if (number === item.current) return null;
    return Number.isSafeInteger(number) && number > item.current ? { request_limit: { ...item.rule, request_limit: number } } : 'invalid';
  }
  if (number === item.current / 1000) return null;
  const millis = Math.round(number * 1000);
  return Number.isSafeInteger(millis) && millis > item.current ? { time_limit: { ...item.rule, limit_milliseconds: millis } } : 'invalid';
}

function ceilingSummary(park: PolicyParkView, item: Candidate): string {
  const money = park.money_policy?.summary;
  const count = park.request_policy?.occupied_before;
  const time = park.time_policy?.summary?.elapsed_milliseconds;
  const measured = item.kind === 'money' && money
    ? `${money.complete ? '' : 'at least '}${money.amount ?? money.valued_subtotal} ${item.rule.currency} estimated API cost`
    : item.kind === 'count' && typeof count === 'number' ? `${count.toLocaleString()} requests used`
      : item.kind === 'time' && typeof time === 'number' && Number.isFinite(time) ? `${(time / 1000).toLocaleString()} seconds used` : '';
  const ceiling = item.kind === 'money' ? `${item.current} ${item.rule.currency}`
    : item.kind === 'count' ? `${item.current.toLocaleString()} requests` : `${(item.current / 1000).toLocaleString()} seconds`;
  return [measured, `ceiling ${ceiling}`, windowLabel(item.rule.window_start, item.rule.window_end)].filter(Boolean).join(' · ');
}

export function PolicyParkCards({ controller, focusParkId, active = true, onOpenConversation }: { readonly controller: PolicyParkController; readonly focusParkId?: string; readonly active?: boolean; readonly onOpenConversation?: (id: string) => Promise<void> }) {
  const parks = controller.page?.items ?? [], focusSearch = useRef(''), focusConsumed = useRef('');
  useEffect(() => {
    if (!active || !focusParkId) { focusSearch.current = ''; focusConsumed.current = ''; return; }
    if (focusSearch.current === focusParkId || !controller.page) return;
    if (parks.some((park) => park.park_id === focusParkId) || !controller.page.has_more) { focusSearch.current = focusParkId; return; }
    if (!controller.busy) controller.more();
  }, [active, controller.busy, controller.more, controller.page, focusParkId, parks]);
  // Drawn only for a ceiling waiting on the person, or the person's own ruling that did not go through; a failed read is logged, not drawn.
  if (parks.length === 0 && !controller.mutationError) return null;
  return <div className="policyParkInbox">
    {controller.mutationError && <p className="policyParkInbox__error" role="alert">{controller.mutationError}</p>}
    {parks.map((park) => <PolicyParkCard key={park.park_id} park={park} controller={controller} focused={active && park.park_id === focusParkId && focusConsumed.current !== focusParkId} onFocused={() => { focusConsumed.current = focusParkId ?? ''; }} onOpenConversation={onOpenConversation} />)}
    {controller.after !== undefined && <button type="button" className="policyParkInbox__more" onClick={controller.first} disabled={controller.busy}>First rulings</button>}
    {controller.page?.has_more && <button type="button" className="policyParkInbox__more" onClick={controller.more} disabled={controller.busy}>More rulings</button>}
  </div>;
}

function PolicyParkCard({ park, controller, focused, onFocused, onOpenConversation }: { readonly park: PolicyParkView; readonly controller: PolicyParkController; readonly focused: boolean; readonly onFocused: () => void; readonly onOpenConversation?: (id: string) => Promise<void> }) {
  const element = useRef<HTMLElement>(null), candidates = useMemo(() => candidatesFor(park), [park]), raiseInput = useRef<HTMLInputElement>(null);
  const [drafts, setDrafts] = useState<Partial<Record<string, string>>>({});
  const locked = controller.busy;
  useEffect(() => { if (focused && element.current) { element.current.focus(); element.current.scrollIntoView({ block: 'center', behavior: 'smooth' }); onFocused(); } }, [focused, onFocused]);
  const fields = candidates.map((item) => {
    const key = `${item.kind}:${item.rule.policy_id}`;
    const value = drafts[key] ?? inputValue(item);
    return { item, key, value, edit: raiseEdit(item, value) };
  });
  const changed = fields.flatMap(({ edit }) => edit === null || edit === 'invalid' ? [] : [edit]);
  const validRaise = changed.length > 0 && !fields.some(({ edit }) => edit === 'invalid');
  const rule = (action: PolicyParkAction, raise?: RaisePatch) => {
    if (!locked) controller.rule(park, commandFor(park, action, raise));
  };
  const raise = () => {
    if (validRaise) rule('raise', changed.reduce<RaisePatch>((patch, edit) => ({ ...patch, ...edit }), {}));
  };
  const unpriced = unpricedModel(park);
  const first = candidates[0];
  const model = unpriced ?? (first?.rule.scope.vendor_model_id || first?.label || 'Policy limit');
  const menu = useRowMenu({ surface: 'board', kind: 'ceiling_ruling', state: park.state, id: park.park_id, label: `Ceiling ruling actions for ${model}` },
    bindRowMenu(parkMenu({ parkId: park.park_id, state: park.state, locked, raisable: candidates.length > 0, conversationId: onOpenConversation ? park.conversation_id : undefined }), {
      raise: () => raiseInput.current?.focus(), send_once: () => rule('send_once'), cancel: () => rule('cancel'),
      open_conversation: () => { if (onOpenConversation) openFromRowMenu(onOpenConversation, park.conversation_id, 'board'); },
      copy_id: () => copyFromRowMenu(park.park_id, 'ruling ID', 'board') }));
  return <article ref={element} id={`policy-park-${park.park_id}`} data-policy-park-id={park.park_id} tabIndex={-1}
    className={`policyParkCard${focused ? ' policyParkCard--focused' : ''}`} aria-label="Pending ceiling ruling" {...menu.rowProps}>
    <div className="policyParkCard__meta"><RowMenuName menu={menu} label={`Actions for ${model}`}><strong title={model}>{model}</strong></RowMenuName><span className="policyParkCard__state">{stateLabel(park.state)}</span></div>
    {unpriced !== undefined && <p className="policyParkCard__question">{unpriced} has no published price, so its money ceiling cannot measure it.</p>}
    {unpriced === undefined && fields.length === 0 && <p className="policyParkCard__question">A policy ceiling is waiting for your decision.</p>}
    {fields.map(({ item, key }) => <p className="policyParkCard__question" key={key}>{ceilingSummary(park, item)}</p>)}
    {canRule(park.state) && candidates.length > 0 && <div className="policyParkCard__raise">
      {fields.map(({ item, key, value, edit }, index) => {
        const invalid = edit === 'invalid';
        const errorId = `policy-park-${park.park_id}-${item.kind}-error`;
        const label = item.kind === 'money' ? `estimated API cost in ${item.rule.currency}` : item.kind === 'count' ? 'request limit' : 'time limit in seconds';
        return <div className="policyParkCard__ceiling" key={key}>
          <label>New {label}
            <input ref={index === 0 ? raiseInput : undefined} type={item.kind === 'money' ? 'text' : 'number'}
              inputMode={item.kind === 'count' ? 'numeric' : 'decimal'}
              min={item.kind === 'money' ? undefined : item.kind === 'count' ? item.current : item.current / 1000}
              step={item.kind === 'money' ? undefined : item.kind === 'count' ? 1 : 0.001}
              maxLength={item.kind === 'money' ? 128 : undefined}
              value={value}
              onChange={(event) => {
                const next = event.currentTarget.value;
                setDrafts((current) => ({ ...current, [key]: next }));
              }}
              disabled={locked} aria-invalid={invalid || undefined} aria-describedby={invalid ? errorId : undefined} />
          </label>
          {invalid && <p id={errorId} className="policyParkCard__ceilingError">Enter {item.kind === 'count' ? 'a whole number' : 'a number'} above the current ceiling.</p>}
        </div>;
      })}
    </div>}
    <div className="policyParkCard__actions">
      {(unpriced === undefined || candidates.length > 0) && <button type="button" onClick={raise} disabled={locked || !canRule(park.state) || !validRaise}>{candidates.length > 1 ? 'Raise ceilings' : 'Raise the ceiling'}</button>}
      <button type="button" onClick={() => rule('send_once')} disabled={locked || !canRule(park.state)}>Send once</button>
      <button type="button" onClick={() => rule('cancel')} disabled={locked || !canCancel(park.state)}>Cancel</button>
    </div>
    {/* Ids stay on the card's menu (Copy ruling ID); the details hold only the reason and the ceilings' windows. */}
    <details className="policyParkCard__details"><summary>Ruling details</summary><p>{park.reason}</p>
      {fields.map(({ item, key }) => <p key={key}>{item.label} · {item.rule.window_start} to {item.rule.window_end}</p>)}</details>
    {menu.element}
  </article>;
}
