/** The one way Admin shows an instant: the viewer's locale date and time, the same format as every other surface. */
export function adminTime(value: string | undefined, fallback = 'time not reported'): string {
  if (!value) return fallback;
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? value : at.toLocaleString();
}
