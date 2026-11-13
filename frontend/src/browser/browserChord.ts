// A focused page takes browser chords with Command on macOS and with Control
// elsewhere (cmd/gormlin/browserkeyboard.go), so chord text names that key.
const mac = typeof navigator !== 'undefined' && navigator.platform.startsWith('Mac');

/** Operator text for a primary-modifier chord: chordText('Shift+O') is Cmd+Shift+O on macOS and Ctrl+Shift+O elsewhere. */
export const chordText = (keys: string): string => `${mac ? 'Cmd' : 'Ctrl'}+${keys}`;

/** The aria-keyshortcuts value of the same chord. */
export const chordAria = (keys: string): string => `${mac ? 'Meta' : 'Control'}+${keys}`;

/** True when the event holds the platform's chord key without the other one: Command on macOS, Control elsewhere. */
export const primaryChord = (event: KeyboardEvent): boolean => (mac ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey);

/** True on macOS, where Control+Tab still switches tabs and Option+Arrow in a text field moves the caret by word. */
export const macKeyboard = mac;
