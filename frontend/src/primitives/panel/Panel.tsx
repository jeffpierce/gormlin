import type { HTMLAttributes, ReactNode } from 'react';
import './panel.css';

/*
 * Design anchors:
 * - README.md "The design system, in one page" — surfaces (sunken/base/
 *   raised/overlay) and the radius vocabulary (4 chips / 5-7 rows / 8-10
 *   cards+inputs / 12-14 modals / 999 pills).
 * - Redesign-C2-MissionControl.dc.html:167 (10px radius, 1px
 *   oklch(0.30 0.01 260) border == --color-border-default composited via
 *   --color-border-subtle for the quieter recurring container, background
 *   oklch(0.118 0.008 260) surface).
 * - Redesign-C2-MissionControl.dc.html:649 (12px radius dropdown/menu
 *   surface) selected via radius="panel".
 * - Redesign-C2-MissionControl.dc.html:898,978,1010,1028 (flush 10px-radius
 *   list containers: border-subtle, surface-raised background, overflow
 *   hidden, no padding) selected via padded={false}.
 * - Gormlin Alerts and Ceilings.dc.html:61 (18px/20px padded card, matched
 *   here by the --space-lg default padding).
 */

export type PanelSurface = 'sunken' | 'base' | 'raised' | 'overlay';
export type PanelRadius = 'card' | 'panel';

export interface PanelProps extends Omit<HTMLAttributes<HTMLDivElement>, 'className'> {
  /** Background tier. Defaults to the recurring card surface, "raised". */
  readonly surface?: PanelSurface;
  /** 10px "card" (the common container) or 12px "panel" (menus/dropdowns). */
  readonly radius?: PanelRadius;
  /** False renders the flush list-container variant: no padding, clipped. */
  readonly padded?: boolean;
  /** False removes the 1px border for a borderless nested panel. */
  readonly bordered?: boolean;
  readonly className?: string;
  readonly children?: ReactNode;
}

export function Panel({
  surface = 'raised',
  radius = 'card',
  padded = true,
  bordered = true,
  className,
  children,
  ...rest
}: PanelProps) {
  const classes = ['panel', className].filter(Boolean).join(' ');

  return (
    <div
      className={classes}
      data-surface={surface}
      data-radius={radius}
      data-padded={padded}
      data-bordered={bordered}
      {...rest}
    >
      {children}
    </div>
  );
}

export default Panel;
