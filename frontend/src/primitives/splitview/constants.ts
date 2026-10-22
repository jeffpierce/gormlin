/** Geometry from README.md:137-139 and Redesign-C2-MissionControl.dc.html:216-224. */
export const SPLIT_VIEW_CHAT_MIN_WIDTH = 380;
export const SPLIT_VIEW_DIVIDER_WIDTH = 8;

/**
 * DERIVED viability floor: 380px chat minimum + 8px divider + a 320px stage
 * reading floor. Below 708px the split stacks before a horizontal pane can
 * collapse. The 320px floor is an explicit component policy, not a prototype
 * measurement.
 */
export const SPLIT_VIEW_STAGE_MIN_WIDTH = 320;
export const SPLIT_VIEW_VIABILITY_WIDTH =
  SPLIT_VIEW_CHAT_MIN_WIDTH +
  SPLIT_VIEW_DIVIDER_WIDTH +
  SPLIT_VIEW_STAGE_MIN_WIDTH;

export type SplitViewLayout = 'side-by-side' | 'stacked';
