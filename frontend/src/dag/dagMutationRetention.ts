import type { DAGCreateCommand } from '../bridge/generated/dag.gen';

// Only a create is kept: the host dedupes it by command id, so sending the same payload again cannot make a second
// run. Stop and Cancel are repeatable. Retry saves its own request and status shows when it starts.
export type RetainedDAGMutation = { contextKey: string; kind: 'create'; payload: DAGCreateCommand };

// Admin conditionally unmounts the panel; this page-session state keeps an
// unconfirmed create visible when the operator returns to it.
let retained: RetainedDAGMutation | null = null;
const listeners = new Set<() => void>();
export const readRetainedDAGMutation = () => retained;
export const subscribeRetainedDAGMutation = (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener); }; };
export const setRetainedDAGMutation = (value: RetainedDAGMutation | null) => { retained = value; listeners.forEach((listener) => listener()); };
