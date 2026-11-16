import { useEffect, useMemo, useRef, useState } from 'react';
import { SchemaPolicyParkRule, type MoneyLimitRule, type PolicyParkAction, type PolicyParkRuleRequest, type PolicyParkView, type RequestLimitRule, type TimeLimitRule } from '../bridge/generated/policyPark.gen';
import { compareMoneyDecimals, isFiniteMoneyDecimal } from '../bridge/moneyDecimal';
import type { PolicyParkController } from './usePolicyParks';
import { RowMenuName, useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import { parkMenu } from './runRowMenu';
import { copyFromRowMenu, openFromRowMenu } from './rowMenuActions';
import './PolicyParkCard.css';

type Candidate = { readonly key: string; readonly label: string; readonly current: number; readonly kind: 'count' | 'time'; readonly rule: RequestLimitRule | TimeLimitRule; readonly revision: number | string | null }
  | { readonly key: string; readonly label: string; readonly current: string; readonly kind: 'money'; readonly rule: MoneyLimitRule; readonly revision: number | string | null };
/** A money ceiling held this request because its model has no price, not because the limit was reached: raising the limit cannot release it. */
const unpricedModel = (park: PolicyParkView): string | undefined =>
  park.money_policy?.outcome === 'held' && park.money_policy.reason === 'model_price_unavailable' ? park.money_policy.rule?.scope.vendor_model_id || 'This model' : undefined;
const candidatesFor = (park: PolicyParkView): Candidate[] => [
  ...(park.request_policy?.outcome === 'held' && park.request_policy.rule?.enabled ? [{ key: 'count', label: 'Request count', current: park.request_policy.rule.request_limit, kind: 'count' as const, rule: park.request_policy.rule, revision: park.request_policy.config_revision }] : []),
  ...(park.time_policy?.outcome === 'held' && park.time_policy.rule?.enabled ? [{ key: 'time', label: 'Elapsed time', current: park.time_policy.rule.limit_milliseconds, kind: 'time' as const, rule: park.time_policy.rule, revision: park.time_policy.config_revision }] : []),
  ...(park.money_policy?.outcome === 'held' && park.money_policy.rule?.enabled && unpricedModel(park) === undefined ? [{ key: 'money', label: `Estimated API cost · ${park.money_policy.rule.currency}`, current: park.money_policy.rule.limit_amount, kind: 'money' as const, rule: park.money_policy.rule, revision: park.money_policy.config_revision }] : []),
];
const sameRevision = (value: number | string | null): number | undefined => {
  if (value === null) return undefined;
  const parsed = typeof value === 'number' ? value : Number(value);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : undefined;
};
const commandFor = (park: PolicyParkView, action: PolicyParkAction, raise?: PolicyParkRuleRequest['raise'], revision?: number | string | null): PolicyParkRuleRequest => ({
  schema_version: SchemaPolicyParkRule, command_id: crypto.randomUUID(), park_id: park.park_id, action,
  ...(raise ? { raise } : {}), ...(revision === undefined || sameRevision(revision) === undefined ? {} : { observed_config_revision: sameRevision(revision) }),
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

export function PolicyParkCards({ controller, focusParkId, active = true, onOpenConversation }: { readonly controller: PolicyParkController; readonly focusParkId?: string; readonly active?: boolean; readonly onOpenConversation?: (id: string) => Promise<void> }) {
  const parks = controller.page?.items ?? [], focusSearch = useRef(''), focusConsumed = useRef('');
  useEffect(() => {
    if (!active || !focusParkId) { focusSearch.current = ''; focusConsumed.current = ''; return; }
    if (focusSearch.current === focusParkId || !controller.page) return;
    if (parks.some((park) => park.park_id === focusParkId) || !controller.page.has_more) { focusSearch.current = focusParkId; return; }
    if (!controller.busy) controller.more();
  }, [active, controller.busy, controller.more, controller.page, focusParkId, parks]);
  if (parks.length === 0 && !controller.error && !controller.mutationError && !controller.retained) return null;
  return <div className="policyParkInbox">
    {(controller.error || controller.mutationError) && <p className="policyParkInbox__error" role="alert">{controller.error || controller.mutationError}</p>}
    {controller.retained && <div className="policyParkInbox__retained"><span>Ruling not confirmed.</span><button type="button" onClick={controller.retry} disabled={controller.busy}>Retry exact ruling</button></div>}
    {parks.map((park) => <PolicyParkCard key={park.park_id} park={park} controller={controller} focused={active && park.park_id === focusParkId && focusConsumed.current !== focusParkId} onFocused={() => { focusConsumed.current = focusParkId ?? ''; }} onOpenConversation={onOpenConversation} />)}
    {controller.after !== undefined && <button type="button" className="policyParkInbox__more" onClick={controller.first} disabled={controller.busy || Boolean(controller.retained)}>First rulings</button>}
    {controller.page?.has_more && <button type="button" className="policyParkInbox__more" onClick={controller.more} disabled={controller.busy || Boolean(controller.retained)}>More rulings</button>}
  </div>;
}

function PolicyParkCard({ park, controller, focused, onFocused, onOpenConversation }: { readonly park: PolicyParkView; readonly controller: PolicyParkController; readonly focused: boolean; readonly onFocused: () => void; readonly onOpenConversation?: (id: string) => Promise<void> }) {
  const element = useRef<HTMLElement>(null), candidates = useMemo(() => candidatesFor(park), [park]), raiseInput = useRef<HTMLInputElement>(null);
  const [selectedKey, setSelectedKey] = useState(candidates[0]?.key ?? ''), [draft, setDraft] = useState('');
  const selected = candidates.find((item) => item.key === selectedKey) ?? candidates[0];
  const retained = controller.retained?.park.park_id === park.park_id;
  const locked = controller.busy || Boolean(controller.retained);
  const currentValue = selected?.kind === 'money' ? selected.current : selected?.kind === 'time' ? selected.current / 1000 : selected?.kind === 'count' ? selected.current : undefined;
  const numericCurrentValue = selected?.kind === 'time' ? selected.current / 1000 : selected?.kind === 'count' ? selected.current : undefined;
  useEffect(() => { if (focused && element.current) { element.current.focus(); element.current.scrollIntoView({ block: 'center', behavior: 'smooth' }); onFocused(); } }, [focused, onFocused]);
  useEffect(() => { setDraft(selected && currentValue !== undefined ? String(currentValue) : ''); }, [selected?.key, selected?.current]);
  const numericValue = selected?.kind === 'count' || selected?.kind === 'time' ? Number(draft) : undefined;
  const validRaise = selected?.kind === 'money'
    ? isFiniteMoneyDecimal(draft) && compareMoneyDecimals(draft, selected.current) > 0
    : Boolean(selected && numericCurrentValue !== undefined && numericValue !== undefined && Number.isFinite(numericValue) && numericValue > numericCurrentValue && (selected.kind === 'count' ? Number.isSafeInteger(numericValue) : Number.isSafeInteger(Math.round(numericValue * 1000)) && Math.round(numericValue * 1000) > selected.current));
  const rule = (action: PolicyParkAction, raise?: PolicyParkRuleRequest['raise'], revision?: number | string | null) => {
    if (!locked) controller.rule(park, commandFor(park, action, raise, revision));
  };
  const raise = () => {
    if (!selected || !validRaise) return;
    const update = selected.kind === 'count'
      ? { request_limit: { ...(selected.rule as RequestLimitRule), request_limit: numericValue! } }
      : selected.kind === 'time' ? { time_limit: { ...(selected.rule as TimeLimitRule), limit_milliseconds: Math.round(numericValue! * 1000) } }
        : { money_limit: { ...(selected.rule as MoneyLimitRule), limit_amount: draft } };
    rule('raise', update, selected.revision);
  };
  const measured = selected?.kind === 'money'
    ? park.money_policy?.summary ? `${park.money_policy.summary.complete ? '' : 'at least '}${park.money_policy.summary.amount ?? park.money_policy.summary.valued_subtotal} ${selected.rule.currency} estimated API cost` : 'Estimated API cost unavailable'
    : selected?.kind === 'count'
    ? typeof park.request_policy?.occupied_before === 'number' ? `${park.request_policy.occupied_before.toLocaleString()} requests observed` : 'Request measure unavailable'
    : selected && typeof park.time_policy?.summary?.elapsed_milliseconds === 'number' && Number.isFinite(park.time_policy.summary.elapsed_milliseconds)
      ? `${(park.time_policy.summary.elapsed_milliseconds / 1000).toLocaleString()} seconds observed` : 'Elapsed measure unavailable';
  const ceiling = selected?.kind === 'money' ? `${selected.current} ${selected.rule.currency}` : selected?.kind === 'count' ? `${selected.current.toLocaleString()} requests` : selected ? `${(selected.current / 1000).toLocaleString()} seconds` : 'limit unavailable';
  const raiseLabel = selected?.kind === 'money' ? `estimated API cost in ${selected.rule.currency}` : selected?.kind === 'count' ? 'request limit' : 'time limit in seconds';
  const unpriced = unpricedModel(park);
  const model = unpriced ?? (selected?.rule.scope.vendor_model_id || selected?.label || 'Policy limit');
  const question = unpriced !== undefined ? `${unpriced} has no published price, so its money ceiling cannot measure it.`
    : selected ? `${measured} · ceiling ${ceiling} · ${windowLabel(selected.rule.window_start, selected.rule.window_end)}` : 'A policy ceiling is waiting for your decision.';
  // The card's menu: Send once and Cancel under the buttons' rules, the raise field to type a new ceiling in, and the request's conversation.
  const menu = useRowMenu({ surface: 'board', kind: 'ceiling_ruling', state: park.state, id: park.park_id, label: `Ceiling ruling actions for ${model}` },
    bindRowMenu(parkMenu({ parkId: park.park_id, state: park.state, locked, raisable: candidates.length > 0, conversationId: onOpenConversation ? park.conversation_id : undefined }), {
      raise: () => raiseInput.current?.focus(), send_once: () => rule('send_once'), cancel: () => rule('cancel'),
      open_conversation: () => { if (onOpenConversation) openFromRowMenu(onOpenConversation, park.conversation_id, 'board'); },
      copy_id: () => copyFromRowMenu(park.park_id, 'ruling ID', 'board') }));
  return <article ref={element} id={`policy-park-${park.park_id}`} data-policy-park-id={park.park_id} tabIndex={-1}
    className={`policyParkCard${focused ? ' policyParkCard--focused' : ''}`} aria-label="Pending ceiling ruling" {...menu.rowProps}>
    <div className="policyParkCard__meta"><RowMenuName menu={menu} label={`Actions for ${model}`}><strong title={model}>{model}</strong></RowMenuName><span className="policyParkCard__state">{stateLabel(park.state)}</span></div>
    <p className="policyParkCard__question">{question}</p>
    {canRule(park.state) && candidates.length > 0 && <div className="policyParkCard__raise">
      {candidates.length > 1 && <label>Rule<select value={selected?.key ?? ''} onChange={(event) => setSelectedKey(event.target.value)} disabled={locked}>{candidates.map((item) => <option key={item.key} value={item.key}>{item.label}</option>)}</select></label>}
      {selected && <label>New {raiseLabel}<input ref={raiseInput} type={selected.kind === 'money' ? 'text' : 'number'} inputMode="decimal" min={selected.kind === 'count' ? selected.current + 1 : selected.kind === 'time' ? selected.current / 1000 + 0.001 : undefined} step={selected.kind === 'money' ? undefined : selected.kind === 'count' ? 1 : 0.001} maxLength={selected.kind === 'money' ? 128 : undefined} value={draft} onChange={(event) => setDraft(event.target.value)} disabled={locked} /></label>}
    </div>}
    <div className="policyParkCard__actions">
      {(unpriced === undefined || candidates.length > 0) && <button type="button" onClick={raise} disabled={locked || !canRule(park.state) || !selected || !validRaise}>Raise the ceiling</button>}
      <button type="button" onClick={() => rule('send_once')} disabled={locked || !canRule(park.state)}>Send once</button>
      <button type="button" onClick={() => rule('cancel')} disabled={locked || !canCancel(park.state)}>Cancel</button>
    </div>
    <details className="policyParkCard__details"><summary>Ruling details</summary><p>{park.reason}</p><p>Operation {park.operation_id} · attempt {park.attempt_id} · revision {park.revision}</p><p>Park {park.park_id} · standing agent {park.standing_agent_id} · conversation {park.conversation_id}</p>
      {candidates.map((item) => <p key={item.key}>{item.label}: {item.rule.window_start} to {item.rule.window_end}</p>)}
      {retained && <p>Command {controller.retained?.command.command_id}</p>}</details>
    {menu.element}
  </article>;
}
