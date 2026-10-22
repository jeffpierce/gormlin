import type { ReactNode } from 'react';

export interface UnavailableConversationTab {
  readonly id: string;
  readonly title: string;
  readonly reason: string;
}

export function UnavailableConversationTabs(props: {
  readonly tabs: readonly UnavailableConversationTab[];
  readonly stateError: string;
  readonly onRetryState: () => Promise<void>;
  readonly onRetryTab: (id: string) => Promise<void>;
  readonly onCloseTab: (id: string) => Promise<void>;
  readonly run: (action: Promise<unknown>) => void;
}): ReactNode {
  const { tabs, stateError, onRetryState, onRetryTab, onCloseTab, run } = props;
  if (!stateError && tabs.length === 0) return null;
  return (
    <section className="conversation-restore-status" aria-label="Saved chat tabs">
      {stateError && <div role="alert" className="transcript-local-notice">
        <span>Saved chat tabs could not be loaded. Your saved tab list is still intact. {stateError}</span>
        <button type="button" onClick={onRetryState}>Retry loading tabs</button>
      </div>}
      {tabs.map((tab) => <div className="transcript-local-notice" key={tab.id}>
        <span><strong>{tab.title}</strong> could not be reopened. {tab.reason}</span>
        <button type="button" onClick={() => run(onRetryTab(tab.id))}>Retry</button>
        <button type="button" onClick={() => run(onCloseTab(tab.id))}>Close tab</button>
      </div>)}
    </section>
  );
}
