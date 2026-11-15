import type { DAGCreateCommand, DAGTaskCommand } from '../bridge/generated/dag.gen';

export type RetainedDAGMutation =
  | { contextKey: string; kind: 'create'; payload: DAGCreateCommand; held?: boolean; reason?: string }
  | { contextKey: string; kind: 'control'; payload: DAGTaskCommand };

// Admin conditionally unmounts the panel; this page-session state keeps an
// unresolved operation visible when the operator returns to it.
let retained: RetainedDAGMutation | null = null;
const listeners = new Set<() => void>();
export const readRetainedDAGMutation = () => retained;
export const subscribeRetainedDAGMutation = (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener); }; };
export const setRetainedDAGMutation = (value: RetainedDAGMutation | null) => { retained = value; listeners.forEach((listener) => listener()); };
