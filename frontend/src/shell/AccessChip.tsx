import { CodedMessage } from './CodedMessage';
import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { ChipChevron } from './ChipChevron';
import type { ComposerChipState } from './composerChipState';
import type { PermissionTier } from '../bridge/permissionTierProjection';
import { menuAboveField } from './menuAboveField';
import './AccessChip.css';

type Tier = 'plan' | 'project' | 'full';
const TIERS: readonly Tier[] = ['plan', 'project', 'full'];

export function permissionTierLabel(tier: Tier): string {
  return tier === 'plan' ? 'Plan' : tier === 'project' ? 'Project' : 'Full access';
}

function permissionTierSource(source: NonNullable<ComposerChipState['accessTier']>['source']): string {
  if (source === 'conversation') return 'set for this conversation';
  if (source === 'standing_agent') return "from this standing agent's default";
  if (source === 'admin_default') return 'from the Admin default';
  return "from Gormlin's full access fallback";
}

/** The menu's rows. The inherited tier is the one "Default" row, never also listed as itself (they set the same
 * tier; "Default" is the one that keeps following the default). A tier pinned equal to the default shows as it. */
export function accessRows(inherited: Tier): { readonly value: Tier | 'default'; readonly label: string }[] {
  return [{ value: 'default', label: `${permissionTierLabel(inherited)} (default)` },
    ...TIERS.filter((tier) => tier !== inherited).map((tier) => ({ value: tier, label: permissionTierLabel(tier) }))];
}

/** A listbox menu in the model menu's style; the chip face shows the resolved tier. */
export function AccessChip({ permission, defaultTier, disabled, error, errorId, onChange }: {
  readonly permission: ComposerChipState['accessTier'];
  readonly defaultTier?: PermissionTier | null;
  readonly disabled: boolean;
  readonly error?: string | null;
  readonly errorId?: string;
  readonly onChange?: (tier: PermissionTier | null) => void;
}) {
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const rowRefs = useRef<(HTMLButtonElement | null)[]>([]);
  useEffect(() => { if (open) rowRefs.current[active]?.focus(); }, [open, active]);
  if (permission === null) return <span role="status" className="gormlinComposer__chip gormlinComposer__chip--access">Access unavailable</span>;
  const label = permissionTierLabel(permission.tier);
  const inherited = permission.source === 'conversation' ? defaultTier ?? permission.tier : permission.tier;
  const rows = accessRows(inherited);
  const current = permission.source === 'conversation' && permission.tier !== inherited ? permission.tier : 'default';
  const description = `Permission tier: ${label}, ${permissionTierSource(permission.source)}. Choose this conversation's tier.`;
  const close = (refocus: boolean) => { setOpen(false); if (refocus) triggerRef.current?.focus(); };
  const choose = (value: Tier | 'default') => { close(true); if (value !== current) onChange?.(value === 'default' ? null : value); };
  const rowKey = (event: KeyboardEvent, index: number) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); setActive((index + (event.key === 'ArrowDown' ? 1 : rows.length - 1)) % rows.length); }
    else if (event.key === 'Escape') { event.preventDefault(); close(true); }
  };
  return (
    <>
      <span className="gormlinComposer__accessChipWrap" onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOpen(false); }}>
        <button ref={triggerRef} type="button" disabled={disabled} aria-haspopup="listbox" aria-expanded={open} aria-label={description} title={description}
          aria-describedby={error ? errorId : undefined} data-tier-source={permission.source}
          className={`gormlinComposer__chip gormlinComposer__chip--access gormlinComposer__accessChip gormlin-focus-ring${permission.tier === 'full' ? ' gormlinComposer__chip--elevated' : ''}`}
          onClick={() => { setActive(Math.max(0, rows.findIndex((row) => row.value === current))); setOpen(!open); }}>
          <span className="gormlinComposer__accessChipLabel">{label}</span>
          <ChipChevron />
        </button>
        {open && <div className="gormlinComposer__accessMenu" style={menuAboveField(triggerRef.current)} role="listbox" aria-label="Permission tier for this conversation">
          {rows.map((row, index) => <button key={row.value} type="button" role="option" aria-selected={row.value === current} tabIndex={index === active ? 0 : -1}
            ref={(node) => { rowRefs.current[index] = node; }} className="gormlinComposer__accessOption" onKeyDown={(event) => rowKey(event, index)}
            onClick={() => choose(row.value)}>{row.label}</button>)}
        </div>}
      </span>
      {error && <span id={errorId} className="gormlinComposer__accessError" role="alert"><CodedMessage text={error} /></span>}
    </>
  );
}
