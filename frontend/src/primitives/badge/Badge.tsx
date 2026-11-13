import './badge.css';

/*
 * Design: count badges use one pair, background oklch(0.32 0.07 195) with
 * color oklch(0.90 0.12 195) (9.54:1). Do not invert to dark-on-bright for
 * individual badges; that broke the downloads badge at 4.47:1. colors.css
 * carries this exact pair as --color-badge-count-background /
 * --color-badge-count-text. Sizes: unread tab badge 16px with 10.5px type,
 * active tab badge 17px, corner overlay badge 14px with 10px type; counts
 * above the cap show "99+".
 *
 * The background/text pair is intentionally NOT a prop. There is no channel
 * through which a caller can invert it to dark-on-bright, because the only
 * inputs this component accepts are the count, its cap, and a size — never a
 * colour.
 */

export type BadgeSize = 'xs' | 'sm' | 'md';

export interface BadgeProps {
  /** The observed count. Never a percentage or an inferred figure. */
  readonly count: number;
  readonly size?: BadgeSize;
  /** Values above this render as "<max>+"; matches the dc.html "99+" cap. */
  readonly max?: number;
  readonly className?: string;
  /** Supply when the badge is not already described by a labelled parent. */
  readonly 'aria-label'?: string;
}

function formatCount(count: number, max: number): string {
  if (!Number.isFinite(count)) {
    return '0';
  }

  const whole = Math.max(0, Math.trunc(count));
  return whole > max ? `${max}+` : String(whole);
}

export function Badge({
  count,
  size = 'sm',
  max = 99,
  className,
  'aria-label': ariaLabel,
}: BadgeProps) {
  const classes = ['badge', className].filter(Boolean).join(' ');

  return (
    <span className={classes} data-size={size} aria-label={ariaLabel}>
      {formatCount(count, max)}
    </span>
  );
}

export default Badge;
