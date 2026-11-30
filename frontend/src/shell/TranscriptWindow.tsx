import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';

const GROUP_SIZE = 20;
const ESTIMATED_ROW_PX = 120;
const OVERSCAN_PX = 900;

/** Renders measured groups close to the transcript viewport. */
export function TranscriptWindow<T>({ items, renderItem }: {
  readonly items: readonly T[];
  readonly renderItem: (item: T) => ReactNode;
}) {
  const scrollerRef = useRef<HTMLElement | null>(null);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const anchorRef = useRef<{ id: string; offset: number } | null>(null);
  const heightsRef = useRef<number[]>([]);
  const [scroll, setScroll] = useState({ top: 0, height: 600 });
  const [measureRevision, setMeasureRevision] = useState(0);
  const [focusMessageId, setFocusMessageId] = useState<string | null>(null);
  const groups = Math.ceil(items.length / GROUP_SIZE);
  const heights = heightsRef.current;
  for (let i = 0; i < groups; i += 1) heights[i] ??= GROUP_SIZE * ESTIMATED_ROW_PX;
  heights.length = groups;
  const offsets = useMemo(() => {
    const values: number[] = [0];
    for (let i = 0; i < groups; i += 1) values.push(values[i] + heights[i] + 18);
    return values;
  }, [groups, heights, measureRevision, scroll]);
  const total = Math.max(0, (offsets[groups] ?? 0) - 18);
  const first = Math.max(0, offsets.findIndex((top, i) => i < groups && top + heights[i] >= scroll.top - OVERSCAN_PX));
  let last = first;
  while (last < groups && offsets[last] < scroll.top + scroll.height + OVERSCAN_PX) last += 1;

  const onScroll = useCallback(() => {
    const el = scrollerRef.current;
    if (el) {
      const rows = el.querySelectorAll<HTMLElement>('[data-transcript-row-id]');
      const row = Array.from(rows).find((candidate) => candidate.getBoundingClientRect().bottom > el.getBoundingClientRect().top);
      if (row) anchorRef.current = { id: row.dataset.transcriptRowId!, offset: row.getBoundingClientRect().top - el.getBoundingClientRect().top };
      setScroll({ top: el.scrollTop, height: el.clientHeight || 600 });
    }
  }, []);
  useLayoutEffect(() => {
    const measure = rootRef.current?.parentElement;
    const scroller = measure?.closest<HTMLElement>('.transcriptViewport__scroller') ?? measure?.parentElement;
    if (!scroller) return;
    scrollerRef.current = scroller;
    scroller.addEventListener('scroll', onScroll, { passive: true });
    onScroll();
    return () => { scroller.removeEventListener('scroll', onScroll); scrollerRef.current = null; };
  }, [onScroll]);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const reveal = (event: Event) => {
      const id = (event as CustomEvent<string>).detail;
      const index = items.findIndex((item) => (item as { id?: string }).id === id);
      if (index < 0 || !scrollerRef.current) return;
      scrollerRef.current.scrollTop = offsets[Math.floor(index / GROUP_SIZE)];
      setScroll({ top: scrollerRef.current.scrollTop, height: scrollerRef.current.clientHeight || 600 });
      setFocusMessageId(id);
    };
    root.addEventListener('gormlin-transcript-reveal', reveal);
    return () => root.removeEventListener('gormlin-transcript-reveal', reveal);
  }, [items, offsets]);

  useLayoutEffect(() => {
    if (!focusMessageId) return;
    const target = [...(rootRef.current?.querySelectorAll<HTMLElement>('[data-transcript-row-id]') ?? [])]
      .find((row) => row.dataset.transcriptRowId === focusMessageId);
    if (target) { target.focus(); setFocusMessageId(null); }
  }, [focusMessageId, first, last, measureRevision]);

  useEffect(() => {
    const root = rootRef.current;
    if (!root || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver((entries) => {
      let changed = false;
      for (const entry of entries) {
        const index = Number((entry.target as HTMLElement).dataset.transcriptGroup);
        const height = entry.contentRect.height;
        if (Number.isInteger(index) && heights[index] !== height) {
          heights[index] = height;
          changed = true;
        }
      }
      if (changed) {
        const anchor = anchorRef.current;
        const scroller = scrollerRef.current;
        if (anchor && scroller) {
          const row = scroller.querySelector<HTMLElement>(`[data-transcript-row-id="${CSS.escape(anchor.id)}"]`);
          if (row) scroller.scrollTop += row.getBoundingClientRect().top - scroller.getBoundingClientRect().top - anchor.offset;
        }
        setMeasureRevision((revision) => revision + 1);
      }
    });
    root.querySelectorAll<HTMLElement>('[data-transcript-group]').forEach((node) => observer.observe(node));
    return () => observer.disconnect();
  }, [first, last, groups, offsets, heights, scroll.top]);

  const rendered: ReactNode[] = [];
  const mounted = new Set<number>();
  if (typeof document === 'undefined') {
    for (let group = 0; group < groups; group += 1) mounted.add(group);
  } else for (let group = first; group < last; group += 1) mounted.add(group);
  const focusedRow = typeof document === 'undefined' ? null : document.activeElement?.closest<HTMLElement>('[data-transcript-row-id]');
  const anchorIndex = anchorRef.current ? items.findIndex((item) => (item as { id?: string }).id === anchorRef.current?.id) : -1;
  if (anchorIndex >= 0) mounted.add(Math.floor(anchorIndex / GROUP_SIZE));
  if (focusedRow) {
    const index = items.findIndex((item) => (item as { id?: string }).id === focusedRow.dataset.transcriptRowId);
    if (index >= 0) mounted.add(Math.floor(index / GROUP_SIZE));
  }
  for (const group of [...mounted].sort((a, b) => a - b)) {
    const start = group * GROUP_SIZE;
    rendered.push(<div key={group} data-transcript-group={group} className="gormlinTranscript__windowGroup"
      style={{ top: offsets[group], left: 0, right: 0 }}>
      {items.slice(start, Math.min(start + GROUP_SIZE, items.length)).map(renderItem)}
    </div>);
  }
  return <div ref={rootRef} className="gormlinTranscript__window" style={{ height: total }}>{rendered}</div>;
}
