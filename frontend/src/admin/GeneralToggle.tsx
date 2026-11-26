/** General-panel switches. A switch is either bound to a host config field
 * (ConfigToggle) or honestly unavailable (UnavailableToggle): never a
 * clickable-looking "off" switch with nothing behind it. */
export type ToggleKey = 'showThinking' | 'sidebarCollapsed' | 'privateTabAgentAccess' | 'blockPrivatePopups';
export interface GeneralToggleSpec { readonly label: string; readonly help?: string; /** The longer explanation: the help line’s tooltip, never on the page. */ readonly detail?: string; readonly key?: ToggleKey }

const toggleID = (label: string): string => `general-toggle-${label}`.toLowerCase().replace(/[^a-z0-9]+/g, '-');

export function UnavailableToggle({ toggle, reason }: { readonly toggle: GeneralToggleSpec; readonly reason?: string }) {
  const id = toggleID(toggle.label);
  const note = reason ?? toggle.help;
  return <div className="generalPanel__toggleRow">
    <button type="button" role="switch" aria-checked={false} className="generalPanel__toggle" disabled aria-labelledby={`${id}-label`} aria-describedby={note ? `${id}-help` : undefined}><span /></button>
    <span><strong id={`${id}-label`}>{toggle.label}<span className="generalPanel__toggleState">Unavailable</span></strong>{note && <small id={`${id}-help`} title={reason ? undefined : toggle.detail}>{note}</small>}</span>
  </div>;
}

export interface ConfigToggleProps {
  readonly toggle: GeneralToggleSpec;
  readonly value: boolean | null;
  readonly dirty: boolean;
  readonly busy: boolean;
  readonly onChange: (next: boolean) => void;
}

/** A real switch over one General config boolean. null = the host did not report it. */
export function ConfigToggle({ toggle, value, dirty, busy, onChange }: ConfigToggleProps) {
  if (value === null) return <UnavailableToggle toggle={toggle} reason="The attached host did not report this setting." />;
  const id = toggleID(toggle.label);
  return <div className={`generalPanel__toggleRow${dirty ? ' generalPanel__toggleRow--dirty' : ''}`}>
    <button type="button" role="switch" aria-checked={value} className="generalPanel__toggle" disabled={busy}
      aria-labelledby={`${id}-label`} aria-describedby={toggle.help ? `${id}-help` : undefined} onClick={() => onChange(!value)}><span /></button>
    <span><strong id={`${id}-label`}>{toggle.label}<span className="generalPanel__toggleState">{value ? 'On' : 'Off'}{dirty ? ' · unsaved' : ''}</span></strong>{toggle.help && <small id={`${id}-help`} title={toggle.detail}>{toggle.help}</small>}</span>
  </div>;
}
