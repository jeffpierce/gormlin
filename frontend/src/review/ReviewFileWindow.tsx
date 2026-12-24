import { Fragment, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import type { ReviewManifestFile } from './reviewManifest';

/** How far outside the visible part of the scroll a file is drawn; useNearDiffs reads the diffs of the same files. */
const OVERSCAN_PX = 1200;

/**
 * Draws the files of a change that are near the visible part of the scroller
 * this is put in, down it or `across` it, and empty space of the same size in
 * place of the others. Each `draw` returns one element. The first and the last
 * file, the `active` one and those beside a focused one are always drawn, so
 * Tab goes on from file to file. A diff that had focus stays drawn, and with
 * it the lines the person opened there.
 */
export function ReviewFileWindow({ files, across = false, gap = 0, active, estimate, draw }: {
  readonly files: readonly ReviewManifestFile[]; readonly across?: boolean; readonly gap?: number; readonly active: number;
  /** Pixels a file is expected to take until it was drawn once. */
  readonly estimate: (file: ReviewManifestFile) => number;
  readonly draw: (file: ReviewManifestFile, index: number) => ReactNode;
}) {
  const root = useRef<HTMLDivElement>(null);
  const sizes = useRef(new Map<number, number>());
  const [near, setNear] = useState({ first: 0, last: 0 });
  const [focused, setFocused] = useState<ReadonlySet<number>>(new Set());
  const sizeOf = (index: number) => sizes.current.get(index) ?? estimate(files[index]);

  const drawn = new Set<number>([0, files.length - 1, active]);
  for (let index = near.first; index <= near.last; index += 1) drawn.add(index);
  for (const index of focused) drawn.add(index - 1).add(index).add(index + 1);
  /** What each child is: a file, or the space of the files left out. */
  const slots: (number | null)[] = [];
  const rendered: ReactNode[] = [];
  let next = 0;
  for (const index of [...drawn].filter((item) => item >= 0 && item < files.length).sort((a, b) => a - b)) {
    if (index > next) {
      let space = -gap;
      for (let left = next; left < index; left += 1) space += sizeOf(left) + gap;
      slots.push(null);
      rendered.push(<div key={`before-${index}`} aria-hidden="true" style={across ? { flex: '0 0 auto', width: space } : { height: space }} />);
    }
    slots.push(index);
    rendered.push(<Fragment key={index}>{draw(files[index], index)}</Fragment>);
    next = index + 1;
  }

  useLayoutEffect(() => {
    const list = root.current, scroller = list?.parentElement;
    if (!list || !scroller) return undefined;
    const place = () => {
      const extent = across ? scroller.clientWidth : scroller.clientHeight;
      if (extent === 0) return; // not shown now
      const start = (across ? scroller.scrollLeft : scroller.scrollTop) - OVERSCAN_PX, end = start + extent + 2 * OVERSCAN_PX;
      let first = files.length - 1, last = 0, at = 0;
      for (let index = 0; index < files.length && at < end; index += 1) {
        at += sizeOf(index) + gap;
        if (at > start) first = Math.min(first, index);
        last = index;
      }
      setNear((held) => held.first === first && held.last === last ? held : { first, last });
    };
    const measure = () => {
      const edge = scroller.getBoundingClientRect().left;
      let shift = 0;
      slots.forEach((index, at) => {
        const box = list.children[at] as HTMLElement;
        const size = across ? box.offsetWidth : box.offsetHeight;
        if (index === null || size === 0) return;
        // The browser holds what is on screen in place when a height above it changes, but not when a width beside it does.
        if (across && box.getBoundingClientRect().left < edge) shift += size - sizeOf(index);
        sizes.current.set(index, size);
      });
      if (shift !== 0) scroller.scrollLeft += shift;
      place();
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(scroller);
    slots.forEach((index, at) => { if (index !== null) observer.observe(list.children[at]); });
    scroller.addEventListener('scroll', place, { passive: true });
    return () => { observer.disconnect(); scroller.removeEventListener('scroll', place); };
  });

  return <div ref={root} style={{ display: 'contents' }} onFocus={(event) => {
    const index = slots[[...event.currentTarget.children].findIndex((child) => child.contains(event.target))];
    if (index !== null && index !== undefined) setFocused((held) => held.has(index) ? held : new Set(across ? [index] : [...held, index]));
  }}>{rendered}</div>;
}
