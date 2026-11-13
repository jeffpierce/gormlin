import './DiscordMark.css';

/* Marks an input that arrived over the Discord DM bridge (project lead, 2026-09-24: "Use the discord icon if it comes from there."). */
export function DiscordMark() {
  return <svg className="gormlinDiscordMark" role="img" aria-label="via Discord" viewBox="0 0 24 24" width="14" height="14">
    <title>via Discord</title>
    <path fill="currentColor" d="M20.3 4.4A19.8 19.8 0 0 0 15.4 3l-.2.5a18 18 0 0 0-6.4 0L8.6 3a19.8 19.8 0 0 0-4.9 1.4C.6 9 -.2 13.5.2 18a20 20 0 0 0 6 3l1.3-2.1a13 13 0 0 1-2-1l.5-.4a14.2 14.2 0 0 0 12 0l.5.4a13 13 0 0 1-2 1L17.8 21a20 20 0 0 0 6-3c.5-5.2-.8-9.7-3.5-13.6ZM8.5 15.3c-1.2 0-2.1-1.1-2.1-2.4s.9-2.4 2.1-2.4 2.1 1.1 2.1 2.4-.9 2.4-2.1 2.4Zm7 0c-1.2 0-2.1-1.1-2.1-2.4s.9-2.4 2.1-2.4 2.1 1.1 2.1 2.4-.9 2.4-2.1 2.4Z"/>
  </svg>;
}
