import { reportActiveUIEvent } from '../diagnostic/uiEvent';

type Geometry = { top: number; height: number; viewport: number };

const lastReportedAt = new Map<string, number>();

/** Emit rate-limited scroll geometry only; never include transcript content. */
export function reportTranscriptScrollDecision(
  decision: string,
  previous: Geometry,
  current: Geometry,
  followBefore: boolean,
  followAfter: boolean,
  gestureActive: boolean,
  expectedLayoutTop: number,
): void {
  const now = Date.now();
  if (now - (lastReportedAt.get(decision) ?? 0) < 300) return;
  lastReportedAt.set(decision, now);
  reportActiveUIEvent({ level: 'info', event: 'transcript.scroll_follow_decision', surface: 'chat', fields: {
    decision,
    previous_top: previous.top,
    current_top: current.top,
    previous_scroll_height: previous.height,
    current_scroll_height: current.height,
    previous_viewport_height: previous.viewport,
    current_viewport_height: current.viewport,
    expected_layout_top: expectedLayoutTop,
    follow_before: followBefore,
    follow_after: followAfter,
    gesture_active: gestureActive,
  } });
}
