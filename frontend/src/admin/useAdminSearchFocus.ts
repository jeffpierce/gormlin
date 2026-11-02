import { useEffect, useState, type RefObject } from 'react';
import { findSearchTarget } from './adminSearchIndex';

const MATCH_CLASS = 'adminView__match';
const WAIT_MS = 3000;

/**
 * After the person opens a section from a search, scrolls to the first heading
 * or label that matches what they typed and marks it. Section bodies load their
 * settings asynchronously, so the page is watched for up to three seconds; if
 * nothing on it matches, that is announced instead of staying silent.
 * Returns the announcement for a polite live region.
 */
export function useAdminSearchFocus(body: RefObject<HTMLElement | null>, section: string, request: { readonly query: string; readonly id: number } | null): string {
  const [announcement, setAnnouncement] = useState('');
  useEffect(() => {
    const root = body.current;
    if (!root || !request || request.query.trim() === '') return;
    let marked: HTMLElement | null = null;
    const attempt = (): boolean => {
      const target = findSearchTarget(root, request.query);
      if (!target) return false;
      marked?.classList.remove(MATCH_CLASS);
      target.classList.add(MATCH_CLASS);
      marked = target;
      target.scrollIntoView({ block: 'start' });
      setAnnouncement(`Found “${request.query.trim()}”: ${(target.textContent ?? '').trim().slice(0, 80)}`);
      return true;
    };
    if (attempt()) return () => marked?.classList.remove(MATCH_CLASS);
    const observer = new MutationObserver(() => { if (attempt()) observer.disconnect(); });
    observer.observe(root, { childList: true, subtree: true, characterData: true });
    const timer = window.setTimeout(() => {
      observer.disconnect();
      if (!marked) setAnnouncement(`No setting named “${request.query.trim()}” is on this page.`);
    }, WAIT_MS);
    return () => { observer.disconnect(); window.clearTimeout(timer); marked?.classList.remove(MATCH_CLASS); };
  }, [body, section, request]);
  return announcement;
}
