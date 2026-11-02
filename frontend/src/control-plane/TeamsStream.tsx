import type { HostClient } from '../bridge/client';
import type { DAGAttemptSnapshot, DAGLogEntry, DAGResultRef, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import type { TeamsDelivery, TeamsMember, TeamsMessage } from '../bridge/teamsClient';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type StateKind } from '../state-vocab';
import { ChildResultProse } from './ChildResultProse';
import { TeamsAvatar } from './TeamsAvatar';
import { TeamsMachineRow } from './TeamsMachineRow';
import { TeamsReply, TeamsReplyDetails } from './TeamsReply';

const deliveryState = (state: string): StateKind => state === 'accepted' ? 'accepted' : state === 'completed' ? 'completed' : state === 'failed' ? 'failed' : state === 'pending' ? 'pending' : state === 'held' ? 'holding' : 'failed';
const deliveryExecutionState = (delivery: TeamsDelivery): StateKind => delivery.error === 'inbox_removed' ? 'cancelled' : delivery.execution_outcome === 'completed' ? 'completed' : delivery.execution_outcome === 'failed' ? 'failed' : delivery.execution_outcome === 'cancelled' ? 'cancelled' : delivery.execution_outcome === 'held' ? 'holding' : delivery.execution_outcome === 'interrupted' ? 'interrupted' : deliveryState(delivery.state);
const deliveryExecutionLabel = (delivery: TeamsDelivery): string => {
  if (delivery.error === 'inbox_removed') return 'Removed before delivery';
  if (delivery.state === 'failed' && !delivery.operation_id) return `Delivery failed${delivery.error ? ` — ${delivery.error.replace(/_/g, ' ')}` : ''}`;
  return delivery.execution_outcome === 'completed' ? 'Completed' : delivery.execution_outcome === 'failed' ? 'Failed' : delivery.execution_outcome === 'cancelled' ? 'Cancelled' : delivery.execution_outcome === 'held' ? 'Held' : delivery.execution_outcome === 'interrupted' ? 'Interrupted' : delivery.state === 'accepted' ? 'Accepted' : delivery.state === 'pending' ? 'Pending' : delivery.state === 'completed' ? 'Completed' : delivery.state === 'failed' ? 'Failed' : delivery.state === 'interrupted' ? 'Interrupted' : delivery.state === 'held' ? 'Held' : delivery.state === 'partial' ? 'Partial' : delivery.state;
};
const messageState = (message: TeamsMessage, rows: readonly TeamsDelivery[]): StateKind => rows.length > 0 && rows.every((delivery) => delivery.error === 'inbox_removed' || delivery.execution_outcome === 'cancelled') ? 'cancelled' : deliveryState(message.state);
// Interrupted keeps its own word beside the failed glyph: the delivery was cut
// off before its result was observed.
const messageStateLabel = (message: TeamsMessage, rows: readonly TeamsDelivery[]): string => rows.length > 0 && rows.every((delivery) => delivery.error === 'inbox_removed') ? 'Removed before delivery' : rows.length > 0 && rows.every((delivery) => delivery.execution_outcome === 'cancelled') ? 'Cancelled' : message.state === 'interrupted' ? 'Interrupted' : message.state === 'held' ? 'Held' : message.state === 'partial' ? 'Partial' : message.state === 'accepted' ? 'Accepted' : message.state === 'pending' ? 'Pending' : message.state === 'completed' ? 'Completed' : message.state === 'failed' ? 'Failed' : message.state;
const time = (value: string): string => {
  const parsed = Date.parse(value);
  return Number.isNaN(parsed) ? value : new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', hour12: true }).format(new Date(parsed));
};

interface ResultRow { readonly task: DAGTaskSnapshot; readonly attempt: DAGAttemptSnapshot; readonly result: DAGResultRef }
export interface TeamsStreamProps {
  readonly messages: readonly TeamsMessage[]; readonly run?: DAGRunSnapshot; readonly tasks: readonly DAGTaskSnapshot[]; readonly selectedAgent: string;
  readonly members: readonly TeamsMember[]; readonly eventsOnly: boolean; readonly client: HostClient; readonly resultRows: readonly ResultRow[]; readonly deliveries: Readonly<Record<string, readonly TeamsDelivery[]>>;
  readonly onOpenConversation: (id: string) => Promise<void>; readonly runTitle: string;
}

export function TeamsStream({ messages, run, tasks, selectedAgent, members, eventsOnly, client, resultRows, deliveries, onOpenConversation }: TeamsStreamProps) {
  const taskFor = (log: DAGLogEntry) => tasks.find((task) => task.task_id === log.task_id) ?? tasks.find((task) => Boolean(log.attempt_id && task.attempts.some((attempt) => attempt.attempt_id === log.attempt_id)));
  const logs = (run?.logs ?? []).filter((log) => !selectedAgent || (taskFor(log)?.spec.standing_agent_id ?? run?.parent.standing_agent_id) === selectedAgent);
  const items = [
    ...(eventsOnly ? [] : messages.map((message) => ({ kind: 'message' as const, at: message.created_at, key: `message:${message.message_id}`, message }))),
    ...(run ? logs.map((log) => ({ kind: 'event' as const, at: log.created_at, key: `event:${run.run_id}:${log.sequence}`, log })) : []),
  ].sort((left, right) => Date.parse(left.at) - Date.parse(right.at));
  const agentDisplayName = (id: string): string => members.find((member) => member.standing_agent_id === id)?.display_name ?? id;
  const displayName = (id: string): string => id === client.lastReady()?.endpoint?.principal_id ? 'You' : agentDisplayName(id);
  return <div className="teamsStream" aria-label="Teams activity stream">
    {items.length === 0 && <p className="teamsSurface__empty">{eventsOnly && !run ? 'Select a run to observe machine activity.' : 'No durable activity observed for this destination.'}</p>}
    {items.map((item) => item.kind === 'message' ? <article className="teamsStream__prose" key={item.key}
      data-context-menu-message-id={item.message.message_id} data-context-menu-markdown={item.message.body}
      data-context-menu-failed="false">
      <header><TeamsAvatar name={displayName(item.message.sender_id)} identity={item.message.sender_id} size="sm" /><strong>{displayName(item.message.sender_id)}</strong><StatusIndicator state={stateFor(messageState(item.message, deliveries[item.message.message_id] ?? []))} showWord={false} /><span className="teamsSurface__muted">{messageStateLabel(item.message, deliveries[item.message.message_id] ?? [])}</span><time dateTime={item.message.created_at} title={item.message.created_at}>{time(item.message.created_at)}</time></header>
      <div data-context-menu-message-content=""><p>{item.message.body}</p></div>
      {item.message.channel !== 'team' && (deliveries[item.message.message_id] ?? []).filter((delivery) => delivery.reply?.response).map((delivery) => <TeamsReply key={delivery.delivery_id} delivery={delivery} agentName={displayName(delivery.target_agent_id)} />)}
      {(deliveries[item.message.message_id] ?? []).length > 0 && <details><summary>Delivery evidence</summary><ul aria-label="Delivery outcomes">{(deliveries[item.message.message_id] ?? []).map((delivery) => <li key={delivery.delivery_id}><StatusIndicator state={stateFor(deliveryExecutionState(delivery))} showWord={false} /> {deliveryExecutionLabel(delivery)} · {displayName(delivery.target_agent_id)}<TeamsReplyDetails delivery={delivery} agentName={displayName(delivery.target_agent_id)} onOpenConversation={onOpenConversation} /></li>)}</ul><pre>{JSON.stringify(deliveries[item.message.message_id], null, 2)}</pre></details>}
    </article> : run ? <TeamsMachineRow key={item.key} log={item.log} run={run} task={taskFor(item.log)} agentDisplayName={agentDisplayName} /> : null)}
    {!eventsOnly && resultRows.length > 0 && <details className="teamsStream__results"><summary>Saved agent results ({resultRows.length})</summary>{resultRows.map(({ task, attempt, result }) => <ChildResultProse key={result.result_id} client={client} result={result} child={attempt.child} agentName={displayName(task.spec.standing_agent_id)} title={`${task.spec.title} · attempt ${attempt.ordinal}`} onOpenConversation={onOpenConversation} />)}</details>}
  </div>;
}
