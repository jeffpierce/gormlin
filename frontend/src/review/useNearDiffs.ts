import { useCallback, useEffect, useRef, useState, type RefObject } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewFileDiff, ReviewProposal } from '../bridge/generated/review.gen';
import { reviewFileKey, type ReviewManifestFile } from './reviewManifest';
import { messageOf, readReviewDiff } from './reviewReadProjection';

/** How far outside the visible part of the scroll a file's diff is already read. */
const NEAR = '1200px 0px';
/** Reads at one time, so dragging the scroll bar past hundreds of files does not queue them all. */
const AT_ONCE = 4;

export type NearDiff = ReviewFileDiff | { readonly error: string };

/** A file the index already says everything about: it has no lines to read. */
export const hasNoLines = (file: ReviewManifestFile): boolean => file.binary || file.too_large === true || file.added + file.removed === 0;

/**
 * Reads the first page of each file's diff as the file nears the visible part
 * of the scroll. A file that has left again before its turn is not read; one
 * whose read failed is read again the next time it comes near.
 */
export function useNearDiffs(client: HostClient, proposal: ReviewProposal | null, manifest: readonly ReviewManifestFile[], scroll: RefObject<HTMLElement>) {
  const change = proposal === null ? '' : `${proposal.proposal_id}:${proposal.digest}`;
  const [read, setRead] = useState<{ readonly change: string; readonly diffs: ReadonlyMap<string, NearDiff> }>({ change: '', diffs: new Map() });
  const now = useRef({ client, proposal, manifest, change, diffs: read.diffs });
  now.current = { client, proposal, manifest, change, diffs: read.change === change ? read.diffs : new Map() };
  const near = useRef(new Set<string>()), reading = useRef(new Set<string>());
  const elements = useRef(new Map<string, HTMLElement>());
  const observer = useRef<IntersectionObserver>();
  const pump = useCallback(() => {
    const { client, proposal, manifest, change, diffs } = now.current;
    if (proposal === null) return;
    for (const file of manifest) {
      if (reading.current.size >= AT_ONCE) return;
      const key = reviewFileKey(file), job = `${change}:${key}`;
      if (!near.current.has(key) || diffs.has(key) || reading.current.has(job) || hasNoLines(file)) continue;
      reading.current.add(job);
      void readReviewDiff(client, proposal, file).catch((cause: unknown): NearDiff => ({ error: messageOf(cause, 'The diff of this file could not be read.') })).then((diff) => {
        reading.current.delete(job);
        if (now.current.change !== change) { pump(); return; }
        // Kept here too: the next pump runs before React renders this one.
        now.current.diffs = new Map(now.current.diffs).set(key, diff);
        setRead((held) => ({ change, diffs: new Map(held.change === change ? held.diffs : []).set(key, diff) }));
        pump();
      });
    }
  }, []);
  useEffect(() => {
    if (!change || !scroll.current) return undefined;
    near.current.clear();
    const watch = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        const key = (entry.target as HTMLElement).dataset.file ?? '';
        if (entry.isIntersecting) near.current.add(key); else near.current.delete(key);
        const held = now.current.diffs.get(key);
        if (entry.isIntersecting && held !== undefined && 'error' in held) {
          const diffs = new Map(now.current.diffs); diffs.delete(key); now.current.diffs = diffs;
          setRead({ change, diffs });
        }
      }
      pump();
    }, { root: scroll.current, rootMargin: NEAR });
    observer.current = watch;
    elements.current.forEach((element) => watch.observe(element));
    return () => { watch.disconnect(); observer.current = undefined; };
  }, [change, pump, scroll]);
  /** Each file's section reports itself here. */
  const register = useCallback((key: string, element: HTMLElement | null) => {
    const held = elements.current.get(key);
    if (held !== undefined) observer.current?.unobserve(held);
    if (element === null) { elements.current.delete(key); near.current.delete(key); return; }
    element.dataset.file = key;
    elements.current.set(key, element);
    observer.current?.observe(element);
  }, []);
  return { diffs: now.current.diffs, elements, register };
}
