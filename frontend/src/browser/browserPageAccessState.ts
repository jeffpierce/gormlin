/** A web page's permission request waiting on the operator, anchored to its tab. */
export interface BrowserPagePermissionPayload {
  readonly id: string; readonly tab_id: string; readonly origin: string;
  readonly permissions: readonly string[]; readonly media: boolean; readonly popup: boolean;
}

/** An open page popup window and the tab that opened it (closed with that tab). */
export interface BrowserPopupPayload { readonly id: number; readonly opener_tab_id: string; readonly url: string; readonly title: string }

/** A stored operator decision: "allow" (Always allow) or "block", per origin and permission. */
export interface BrowserPageRulePayload { readonly origin: string; readonly permission: string; readonly decision: string }

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

export function readPagePermissions(value: unknown): BrowserPagePermissionPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(record).filter((p) => typeof p.id === 'string' && typeof p.tab_id === 'string' && typeof p.origin === 'string'
    && Array.isArray(p.permissions) && p.permissions.every((n) => typeof n === 'string')).map((p) => ({
    id: p.id as string, tab_id: p.tab_id as string, origin: p.origin as string, permissions: p.permissions as string[],
    media: p.media === true, popup: p.popup === true,
  }));
}

export function readPopups(value: unknown): BrowserPopupPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(record).filter((p) => Number.isInteger(p.id) && typeof p.url === 'string').map((p) => ({
    id: p.id as number, opener_tab_id: typeof p.opener_tab_id === 'string' ? p.opener_tab_id : '',
    url: p.url as string, title: typeof p.title === 'string' ? p.title : '',
  }));
}

export function readPageRules(value: unknown): BrowserPageRulePayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(record).filter((r) => typeof r.origin === 'string' && typeof r.permission === 'string' && typeof r.decision === 'string')
    .map((r) => ({ origin: r.origin as string, permission: r.permission as string, decision: r.decision as string }));
}

/** Plain words for a permission name; unknown names show as written. */
export function permissionLabel(name: string): string {
  const known: Record<string, string> = {
    camera: 'use your camera', microphone: 'use your microphone', location: 'know your location',
    notifications: 'show notifications', clipboard: 'see text and images on your clipboard', screen_capture: 'share your screen',
    screen_audio: 'share your screen audio', midi_sysex: 'use MIDI devices', sensors: 'use motion and light sensors',
    window_management: 'manage windows on your displays', local_fonts: 'see fonts installed on your computer',
    multiple_downloads: 'download several files', pointer_lock: 'lock your pointer', keyboard_lock: 'lock your keyboard',
    idle_detection: 'know when you are idle', storage_access: 'use its stored data while embedded in another site',
  };
  return known[name] ?? name.replace(/_/g, ' ');
}
