import type { BrowserPagePermission } from './browserClient';

export const securePermissionScopeNote = 'Each secure session starts fresh: saved Allow and Block choices from ordinary browsing do not carry over. Without a choice in this session, the site asks. Remembered choices last only for this secure session and are not saved to settings.';

/** Choice scope, not a claim that a resource or application handoff completed. */
export function permissionOnceNote(p: BrowserPagePermission): string {
  return p.app
    ? 'Open once approves only this link request, with no remembered approval for future links.'
    : 'Allow once approves only this request, with no remembered approval for future requests. Any resulting resource follows its normal browser lifetime.';
}

/** Why a site asking for location will get no position even after Allow: the operating system refuses it, not Gormlin. */
export function systemLocationNote(state: NonNullable<BrowserPagePermission['system_location']>): string {
  return state === 'no_service'
    ? 'This computer has no location service running for apps, so the site will get no location even if you allow it.'
    : 'Location is turned off for apps in your system settings, so the site will get no location even if you allow it.';
}

/** Plain-language labels for host permission names; unknown identifiers stay explicit. */
export function permissionLabel(name: string): string {
  const known: Record<string, string> = {
    ar_session: 'start an augmented reality session',
    camera_pan_tilt_zoom: 'move or zoom your camera',
    camera: 'use your camera', microphone: 'use your microphone', location: 'know your location',
    notifications: 'show notifications', clipboard: 'see text and images on your clipboard', screen_capture: 'share your screen',
    captured_surface_control: 'control a screen or window you shared',
    screen_audio: 'share your screen audio', midi_sysex: 'use MIDI devices', sensors: 'use motion and light sensors',
    window_management: 'manage windows on your displays', local_fonts: 'see fonts installed on your computer',
    multiple_downloads: 'download several files', pointer_lock: 'lock your pointer', keyboard_lock: 'lock your keyboard',
    idle_detection: 'know when you are idle', storage_access: 'use its stored data while embedded in another site',
    top_level_storage_access: 'access its storage while embedded in another site',
    disk_quota: 'use more storage on this computer',
    hand_tracking: 'use hand tracking', identity_provider: 'use a sign-in provider',
    protected_media_identifier: 'identify protected media playback',
    register_protocol_handler: 'handle links for a website protocol',
    vr_session: 'start a virtual reality session', web_app_installation: 'install this website as an app',
    file_system_access: 'read or change files you choose',
    local_network_access: 'connect to devices on your local network',
    local_network: 'connect to devices on your local network',
    loopback_network: 'connect to services on this computer',
  };
  // open_app_<scheme>: a site's links to another application (linear://, zoommtg://).
  if (name.startsWith('open_app_')) {
    const scheme = name.slice('open_app_'.length);
    if (scheme.includes('_')) return `application links (old ambiguous scheme: ${scheme})`;
    return scheme ? `open ${scheme} links in their app` : 'open links in an app';
  }
  return known[name] ?? `ask for the unknown permission “${name}”`;
}

/** Display-only classification. The host remains the authorization authority. */
export function permissionRuleNote(rule: { readonly permission: string; readonly decision: string }): string | null {
  if (rule.permission.startsWith('open_app_')) {
    const scheme = rule.permission.slice('open_app_'.length);
    if (scheme.includes('_')) return 'Needs a new choice: old application scheme is ambiguous. Forget this entry and answer a new request.';
    if (!/^[a-z][a-z0-9+.-]{1,62}$/.test(scheme)) return 'Inactive: application scheme is unreadable. Forget this entry and answer a new request.';
  } else if (!/^[a-z][a-z0-9_]{0,63}$/.test(rule.permission)) return 'Inactive: permission name is unreadable. This entry can be forgotten.';
  return rule.decision === 'allow' || rule.decision === 'block' ? null : 'Inactive: saved answer is unreadable. This entry can be forgotten.';
}
