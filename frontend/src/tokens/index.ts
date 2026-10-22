/** A CSS custom property reference with its semantic name retained in types. */
export type CssVariable<Name extends string> = `var(--${Name})`;
export type CssToken = CssVariable<string>;

export type ThemeName = 'dark' | 'light';

// The packet's seven TaskStatus values and their shape vocabulary (README:82-90).
export type TaskStatus =
  | 'running'
  | 'holding'
  | 'completed'
  | 'failed'
  | 'gated'
  | 'cancelled'
  | 'pending';

export interface PendingToken {
  readonly status: 'PENDING';
  readonly question: string;
}

export interface PendingTokenDecision {
  readonly family: 'text' | 'theme';
  readonly token: string;
  readonly status: 'PENDING';
  readonly question: string;
}

export interface SurfaceTokens {
  readonly sunken: CssVariable<'color-surface-sunken'>;
  readonly base: CssVariable<'color-surface-base'>;
  readonly raised: CssVariable<'color-surface-raised'>;
  readonly overlay: CssVariable<'color-surface-overlay'>;
  readonly scrim: CssVariable<'color-surface-scrim'>;
  readonly selected: CssVariable<'color-surface-selected'>;
  readonly primary: CssVariable<'color-primary'>;
}

export type StateTextTokens = {
  readonly [Status in TaskStatus]: CssToken;
};

export interface TextTokens {
  readonly primary: CssVariable<'color-text-primary'>;
  readonly emphasis: CssVariable<'color-text-emphasis'>;
  readonly secondary: CssVariable<'color-text-secondary'>;
  /** AA-only decoration; never use for task-relevant content (README:476). */
  readonly muted: CssVariable<'color-text-muted'>;
  readonly onPrimary: CssVariable<'color-primary-text'>;
  readonly state: StateTextTokens;
  /** The packet gives only an upper bound; keep the unresolved slot typed. */
  readonly disabled: PendingToken;
}

export type IndicatorTokens = {
  readonly [Status in TaskStatus]: CssToken;
};

export interface BorderTokens {
  readonly subtle: CssVariable<'color-border-subtle'>;
  readonly default: CssVariable<'color-border-default'>;
  readonly focus: CssVariable<'color-border-focus'>;
  readonly selected: CssVariable<'color-border-selected'>;
}

export interface StateToken {
  readonly indicator: CssToken;
  readonly text: CssToken;
  readonly surface: CssToken;
}

export type StateTokens = {
  readonly [Status in TaskStatus]: StateToken;
};

export interface SpacingTokens {
  readonly hairline: CssVariable<'space-hairline'>;
  readonly base: CssVariable<'space-base'>;
  readonly xs: CssVariable<'space-xs'>;
  readonly sm: CssVariable<'space-sm'>;
  readonly md: CssVariable<'space-md'>;
  readonly lg: CssVariable<'space-lg'>;
  readonly xl: CssVariable<'space-xl'>;
  readonly '2xl': CssVariable<'space-2xl'>;
  readonly '3xl': CssVariable<'space-3xl'>;
  readonly targetSm: CssVariable<'target-sm'>;
  readonly targetMin: CssVariable<'target-min'>;
}

export interface RadiusTokens {
  readonly chip: CssVariable<'radius-chip'>;
  readonly row: CssVariable<'radius-row'>;
  readonly control: CssVariable<'radius-control'>;
  readonly card: CssVariable<'radius-card'>;
  readonly panel: CssVariable<'radius-panel'>;
  readonly modal: CssVariable<'radius-modal'>;
  readonly avatar: CssVariable<'radius-avatar'>;
  readonly pill: CssVariable<'radius-pill'>;
}

export interface FocusTokens {
  readonly color: CssVariable<'color-border-focus'>;
  readonly outlineWidth: CssVariable<'focus-outline-width'>;
  readonly outlineOffset: CssVariable<'focus-outline-offset'>;
  readonly backingColor: CssVariable<'color-text-primary'>;
  readonly backingSpread: CssVariable<'focus-shadow-spread'>;
  readonly zoneHighlight: CssVariable<'focus-zone-highlight'>;
}

export interface MotionTokens {
  readonly spinner: CssVariable<'motion-duration-spinner'>;
  readonly reduced: CssVariable<'motion-duration-reduced'>;
}

export interface CompositeTokens {
  readonly countBadgeBackground: CssVariable<'color-badge-count-background'>;
  readonly countBadgeText: CssVariable<'color-badge-count-text'>;
  readonly rulingBackground: CssVariable<'color-action-ruling-background'>;
  readonly rulingText: CssVariable<'color-action-ruling-text'>;
}

export interface EffectTokens {
  readonly menuShadow: CssVariable<'color-shadow-menu'>;
  readonly modalShadow: CssVariable<'color-shadow-modal'>;
}

export interface SemanticTokens {
  readonly surface: SurfaceTokens;
  readonly text: TextTokens;
  readonly border: BorderTokens;
  readonly indicator: IndicatorTokens;
  readonly state: StateTokens;
  readonly spacing: SpacingTokens;
  readonly radius: RadiusTokens;
  readonly focus: FocusTokens;
  readonly motion: MotionTokens;
  readonly composite: CompositeTokens;
  readonly effect: EffectTokens;
}

export interface ThemeSlot {
  readonly selector: string;
  readonly status: 'ready' | 'PENDING';
  readonly tokens: SemanticTokens | null;
}

const cssVar = <Name extends string>(name: Name): CssVariable<Name> =>
  `var(--${name})`;

export const surface = {
  sunken: cssVar('color-surface-sunken'),
  base: cssVar('color-surface-base'),
  raised: cssVar('color-surface-raised'),
  overlay: cssVar('color-surface-overlay'),
  scrim: cssVar('color-surface-scrim'),
  selected: cssVar('color-surface-selected'),
  primary: cssVar('color-primary'),
} as const satisfies SurfaceTokens;

const pendingDisabledText = {
  status: 'PENDING',
  // README:474 gives only this upper bound; no exact value was observed.
  question:
    'What exact dark-theme disabled-text value within the packet bound of <= 0.68 clears the intended contrast target?',
} as const satisfies PendingToken;

export const text = {
  primary: cssVar('color-text-primary'),
  emphasis: cssVar('color-text-emphasis'),
  secondary: cssVar('color-text-secondary'),
  muted: cssVar('color-text-muted'),
  onPrimary: cssVar('color-primary-text'),
  state: {
    running: cssVar('color-state-running-text'),
    holding: cssVar('color-state-holding-text'),
    completed: cssVar('color-state-completed-text'),
    failed: cssVar('color-state-failed-text'),
    gated: cssVar('color-state-gated-text'),
    cancelled: cssVar('color-state-cancelled-text'),
    pending: cssVar('color-state-pending-text'),
  },
  disabled: pendingDisabledText,
} as const satisfies TextTokens;

export const indicator = {
  running: cssVar('color-state-running-indicator'),
  holding: cssVar('color-state-holding-indicator'),
  completed: cssVar('color-state-completed-indicator'),
  failed: cssVar('color-state-failed-indicator'),
  gated: cssVar('color-state-gated-indicator'),
  cancelled: cssVar('color-state-cancelled-indicator'),
  pending: cssVar('color-state-pending-indicator'),
} as const satisfies IndicatorTokens;

export const border = {
  subtle: cssVar('color-border-subtle'),
  default: cssVar('color-border-default'),
  focus: cssVar('color-border-focus'),
  selected: cssVar('color-border-selected'),
} as const satisfies BorderTokens;

// State keeps the packet's indicator/text maps paired without crossing them.
export const state = {
  running: { indicator: indicator.running, text: text.state.running, surface: surface.primary },
  holding: { indicator: indicator.holding, text: text.state.holding, surface: surface.raised },
  completed: { indicator: indicator.completed, text: text.state.completed, surface: surface.raised },
  failed: { indicator: indicator.failed, text: text.state.failed, surface: surface.raised },
  gated: { indicator: indicator.gated, text: text.state.gated, surface: surface.raised },
  cancelled: { indicator: indicator.cancelled, text: text.state.cancelled, surface: surface.sunken },
  pending: { indicator: indicator.pending, text: text.state.pending, surface: surface.raised },
} as const satisfies StateTokens;

export const spacing = {
  hairline: cssVar('space-hairline'),
  base: cssVar('space-base'),
  xs: cssVar('space-xs'),
  sm: cssVar('space-sm'),
  md: cssVar('space-md'),
  lg: cssVar('space-lg'),
  xl: cssVar('space-xl'),
  '2xl': cssVar('space-2xl'),
  '3xl': cssVar('space-3xl'),
  targetSm: cssVar('target-sm'),
  targetMin: cssVar('target-min'),
} as const satisfies SpacingTokens;

export const radius = {
  chip: cssVar('radius-chip'),
  row: cssVar('radius-row'),
  control: cssVar('radius-control'),
  card: cssVar('radius-card'),
  panel: cssVar('radius-panel'),
  modal: cssVar('radius-modal'),
  avatar: cssVar('radius-avatar'),
  pill: cssVar('radius-pill'),
} as const satisfies RadiusTokens;

export const focus = {
  color: border.focus,
  outlineWidth: cssVar('focus-outline-width'),
  outlineOffset: cssVar('focus-outline-offset'),
  backingColor: text.primary,
  backingSpread: cssVar('focus-shadow-spread'),
  zoneHighlight: cssVar('focus-zone-highlight'),
} as const satisfies FocusTokens;

export const motion = {
  spinner: cssVar('motion-duration-spinner'),
  reduced: cssVar('motion-duration-reduced'),
} as const satisfies MotionTokens;

export const composite = {
  countBadgeBackground: cssVar('color-badge-count-background'),
  countBadgeText: cssVar('color-badge-count-text'),
  rulingBackground: cssVar('color-action-ruling-background'),
  rulingText: cssVar('color-action-ruling-text'),
} as const satisfies CompositeTokens;

export const effect = {
  menuShadow: cssVar('color-shadow-menu'),
  modalShadow: cssVar('color-shadow-modal'),
} as const satisfies EffectTokens;

export const semanticTokens = {
  surface,
  text,
  border,
  indicator,
  state,
  spacing,
  radius,
  focus,
  motion,
  composite,
  effect,
} as const satisfies SemanticTokens;

export const tokens = semanticTokens;

export const themeSlots = {
  dark: { selector: ':root', status: 'ready', tokens: semanticTokens },
  // The CSS selector exists, but the light palette is intentionally unfilled.
  light: { selector: ":root[data-theme='light']", status: 'PENDING', tokens: null },
} as const satisfies Readonly<Record<ThemeName, ThemeSlot>>;

export const pendingTokenDecisions = [
  {
    family: 'text',
    token: 'disabled',
    status: 'PENDING',
    question: pendingDisabledText.question,
  },
  {
    family: 'theme',
    token: 'light palette',
    status: 'PENDING',
    question: 'What AAA-verified light value replaces each dark semantic token?',
  },
] as const satisfies readonly PendingTokenDecision[];
