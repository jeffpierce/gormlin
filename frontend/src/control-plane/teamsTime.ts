// One clock for every Teams timestamp, read in the viewer's local time: today
// shows only the time, other days this year add the date ("Nov 2, 3:25 AM"),
// and earlier years add the year, so a stream spanning days reads in order.
// Callers keep the exact wire value in <time dateTime> and title.
const clock: Intl.DateTimeFormatOptions = { hour: 'numeric', minute: '2-digit', hour12: true };
const todayFormat = new Intl.DateTimeFormat('en-US', clock);
const thisYearFormat = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', ...clock });
const earlierFormat = new Intl.DateTimeFormat('en-US', { year: 'numeric', month: 'short', day: 'numeric', ...clock });

/** The display text for a wire timestamp, or null when it does not parse. */
export function teamsTime(value: string, now = new Date()): string | null {
  const parsed = Date.parse(value);
  if (Number.isNaN(parsed)) return null;
  const at = new Date(parsed);
  if (at.getFullYear() !== now.getFullYear()) return earlierFormat.format(at);
  return at.getMonth() === now.getMonth() && at.getDate() === now.getDate() ? todayFormat.format(at) : thisYearFormat.format(at);
}
