import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { UISurface } from '../bridge/uiEventClient';

/** Why a disclosure opened or closed: the person clicked its summary, or a navigation opened it to show a target. */
export type DisclosureCause = 'operator' | 'navigation';

/**
 * Open state of a jobs disclosure. A caller that passes both `open` and `onOpenChange` holds the state, so the
 * disclosure shows as it was left when its panel is mounted again (Admin keeps its Runs disclosures in the shell);
 * without them the panel holds it and starts at `initial` on each mount. Every mount and every change sends a
 * ui.events debug line naming the disclosure, who holds its state and whether it is open.
 */
export function useDisclosureOpen(client: HostClient, disclosure: string, surface: UISurface | undefined, initial: boolean,
  open?: boolean, onOpenChange?: (open: boolean) => void) {
  const [local, setLocal] = useState(initial);
  const held = open !== undefined && onOpenChange !== undefined;
  const expanded = held ? open : local;
  const latest = useRef({ expanded, held, onOpenChange });
  latest.current = { expanded, held, onOpenChange };
  const atMount = useRef({ expanded, held });
  useEffect(() => {
    report(client, 'jobs.disclosure.mounted', surface, { disclosure, open: atMount.current.expanded, holder: atMount.current.held ? 'shell' : 'panel' });
  }, [client, disclosure, surface]);
  const setExpanded = useCallback((next: boolean, cause: DisclosureCause = 'operator') => {
    const current = latest.current;
    // The toggle event that follows React writing `open` on mount reports the state already held: nothing to decide.
    if (next === current.expanded) return;
    report(client, 'jobs.disclosure.changed', surface, { disclosure, open: next, holder: current.held ? 'shell' : 'panel', cause });
    if (current.held && current.onOpenChange) current.onOpenChange(next); else setLocal(next);
  }, [client, disclosure, surface]);
  return [expanded, setExpanded] as const;
}

function report(client: HostClient, event: string, surface: UISurface | undefined, fields: Record<string, string | boolean>): void {
  void client.uiEvent({ level: 'debug', event, ...(surface ? { surface } : {}), fields }).catch(() => undefined);
}
