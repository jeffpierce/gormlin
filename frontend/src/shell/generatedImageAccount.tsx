import { createContext, useContext, useMemo, type ReactNode } from 'react';
import type { TurnRoute } from '../bridge/generated/turnRoute.gen';

/*
 * A generated image's caption names the account that paid for it by its name
 * ("OpenAI · API key"), never by its id: ids belong in logs. The names come
 * from the conversation's own turn routes, which record each turn's account
 * name as it was when the turn ran.
 */

const AccountLabels = createContext<ReadonlyMap<string, string>>(new Map());

export function accountLabelsFromRoutes(routes?: ReadonlyMap<string, TurnRoute>): ReadonlyMap<string, string> {
  const labels = new Map<string, string>();
  for (const route of routes?.values() ?? []) {
    if (route.account_id && route.account_label) labels.set(route.account_id, route.account_label);
  }
  return labels;
}

export function GeneratedImageAccountLabels({ routes, children }: { readonly routes?: ReadonlyMap<string, TurnRoute>; readonly children: ReactNode }) {
  const labels = useMemo(() => accountLabelsFromRoutes(routes), [routes]);
  return <AccountLabels.Provider value={labels}>{children}</AccountLabels.Provider>;
}

/** The account's name when this conversation knows it; undefined otherwise. */
export function useGeneratedImageAccountLabel(accountId?: string): string | undefined {
  const labels = useContext(AccountLabels);
  return accountId ? labels.get(accountId) : undefined;
}
