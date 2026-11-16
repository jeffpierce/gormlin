// BrowserChromeProps.ts owns the props contract of the browser chrome (BrowserChrome.tsx): the view state, the
// address draft and its handlers, the navigation and ask controls, and the trail's size and toggles.
import type { FormEvent } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { BrowserAskTarget, BrowserAnswerState } from './useBrowserAnswer';

export interface BrowserChromeProps {
  readonly state: BrowserViewState; readonly draft: string; readonly onDraftChange: (value: string) => void;
  readonly searchURLPrefix: string | null;
  readonly onEditingChange?: (editing: boolean) => void;
  readonly onSubmit: (event: FormEvent<HTMLFormElement>) => void;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly navigationDisabled: boolean; readonly navigationBusy: boolean; readonly busyActions: ReadonlySet<BrowserControlAction>;
  readonly dismissDisabled?: boolean;
  readonly onAsk?: (prompt: string, observedURL: string, conversationId?: string) => string | null;
  readonly askTargets?: readonly BrowserAskTarget[]; readonly askTargetId?: string | null;
  readonly answer?: BrowserAnswerState | null;
  /** A standing agent's display name, when one was read (useBrowserAgentNames). */
  readonly agentLabel?: (standingAgentId: string | undefined) => string | undefined;
  /** The standing agent that wrote the diff under review, when one is under review. */
  readonly reviewAuthorAgentId?: string;
  readonly trailCollapsed: boolean; readonly trailWidth: number; readonly trailMaxWidth: number;
  readonly onToggleTrail: () => void; readonly onTrailWidthChange: (width: number) => void; readonly onTrailWidthCommit: (width: number) => void;
}
