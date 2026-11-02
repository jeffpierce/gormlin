import { useState } from 'react';
import type { TodoItem, PlanTodoStatus } from '../bridge/generated/plan.gen';
import { TranscriptRow } from './TranscriptRow';
import './PlanCard.css';

const GLYPH: Record<PlanTodoStatus, string> = { pending: '○', in_progress: '◐', done: '●' };
const WORD: Record<PlanTodoStatus, string> = { pending: 'pending', in_progress: 'in progress', done: 'done' };

export function todoDoneCount(items: readonly TodoItem[]): number {
  return items.filter((item) => item.status === 'done').length;
}

/** The checklist both views share: one list, one reading of it. */
export function TodoItems({ items, label }: { readonly items: readonly TodoItem[]; readonly label: string }) {
  return <ul className="todoList" aria-label={label}>
    {items.map((item, index) => <li key={index} className="todoList__item" data-status={item.status}>
      <span className="todoList__glyph" aria-hidden="true">{GLYPH[item.status]}</span>
      <span className="todoList__text">{item.text}</span>
      <span className="todoList__sr"> ({WORD[item.status]})</span>
    </li>)}
  </ul>;
}

/** The checklist pinned above the composer while any item is not done. */
export function TodoChecklist({ items }: { readonly items: readonly TodoItem[] }) {
  const [open, setOpen] = useState(true);
  if (items.length === 0 || todoDoneCount(items) === items.length) return null;
  const summary = `${todoDoneCount(items)} of ${items.length} done`;
  return <section className="todoPinned" aria-label={`Todo list, ${summary}`}>
    <button type="button" className="todoPinned__toggle target-size" aria-expanded={open} onClick={() => setOpen(!open)}>
      <span>Todo</span><span className="todoPinned__summary">{summary}</span>
    </button>
    {open && <div className="todoPinned__body" role="region" aria-label="Todo items" tabIndex={0}><TodoItems items={items} label="Todo items" /></div>}
  </section>;
}

/** The compact transcript card where the agent replaced the list. */
export function TodoCard({ toolCallId, items }: { readonly toolCallId: string; readonly items: readonly TodoItem[] }) {
  const [expanded, setExpanded] = useState(false);
  const summary = items.length === 0 ? 'cleared' : `${todoDoneCount(items)} of ${items.length} done`;
  return <TranscriptRow kind="tool" glyph={<span aria-hidden="true">☰</span>} name="todo" summary={summary} toolCallId={toolCallId}
    ariaLabel={`Todo list update: ${summary}`} expanded={expanded} onToggle={() => setExpanded(!expanded)}>
    {items.length === 0 ? <p className="todoList__empty">The todo list was cleared.</p> : <TodoItems items={items} label="Todo items at this point" />}
  </TranscriptRow>;
}
