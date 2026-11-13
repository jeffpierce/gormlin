import type { BrowserPagePermission } from './browserClient';

/** Why a site asking for location will get no position even after Allow: the operating system refuses it, not Gormlin. */
export function systemLocationNote(state: NonNullable<BrowserPagePermission['system_location']>): string {
  return state === 'no_service'
    ? 'This computer has no location service running for apps, so the site will get no location even if you allow it.'
    : 'Location is turned off for apps in your system settings, so the site will get no location even if you allow it.';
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
  // open_app_<scheme>: a site's links to another application (linear://, zoommtg://).
  if (name.startsWith('open_app_')) return `open ${name.slice('open_app_'.length).replace(/_/g, '-')} links in their app`;
  return known[name] ?? name.replace(/_/g, ' ');
}
