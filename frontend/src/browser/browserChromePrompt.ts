import type { BrowserAskTarget } from './useBrowserAnswer';

/** The question the typed text puts to an agent: the text after an @agent name, or all of it when no name is typed. */
export function questionFor(typed: string, target: BrowserAskTarget): string {
  if (!typed.startsWith('@')) return typed;
  const address = typed.slice(1).trim();
  const names = [target.agentId, target.label].sort((a, b) => b.length - a.length);
  const name = names.find((candidate) => address.toLowerCase() === candidate.toLowerCase() || address.toLowerCase().startsWith(candidate.toLowerCase() + ' '));
  return (name === undefined ? address : address.slice(name.length)).trim();
}

/** The prompt sent to an agent: the question, or a request to summarize the page when none is typed. */
export function promptFor(typed: string, target: BrowserAskTarget): string {
  return questionFor(typed, target) || 'Summarize this page.';
}
