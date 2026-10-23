/** Shared failed-message action used by transcript context menus and row controls. */
export function sendAgain(text: string, send: (text: string, interrupt: boolean) => string | null): string | null {
  return send(text, false);
}
