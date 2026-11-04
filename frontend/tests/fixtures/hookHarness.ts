/**
 * React's hook API for node tests, with no renderer. A hook or component runs as
 * a plain function; its effects run after each pass, and a state change runs it
 * again until nothing changes. Only the hooks the composer picker uses exist here.
 * A test build resolves 'react' to this file for shell sources only (node_modules
 * keeps the real React, so react/jsx-runtime still builds element trees).
 */
interface Cell { value?: unknown; deps?: readonly unknown[]; cleanup?: () => void; set?: (next: unknown) => void }
interface Root { readonly cells: Cell[]; cursor: number; readonly effects: (() => void)[]; dirty: boolean }

let active: Root | null = null;

function cell(): [Root, Cell] {
  if (!active) throw new Error('hook called outside renderHook');
  return [active, active.cells[active.cursor++] ??= {}];
}
const moved = (prior: readonly unknown[] | undefined, deps: readonly unknown[] | undefined) =>
  !prior || !deps || prior.length !== deps.length || prior.some((value, index) => !Object.is(value, deps[index]));

export function useState<T>(initial: T | (() => T)): [T, (next: T | ((prior: T) => T)) => void] {
  const [root, slot] = cell();
  if (!('value' in slot)) slot.value = typeof initial === 'function' ? (initial as () => T)() : initial;
  slot.set ??= (next) => {
    const value = typeof next === 'function' ? (next as (prior: unknown) => unknown)(slot.value) : next;
    if (!Object.is(value, slot.value)) { slot.value = value; root.dirty = true; }
  };
  return [slot.value as T, slot.set as (next: T | ((prior: T) => T)) => void];
}

export function useMemo<T>(make: () => T, deps: readonly unknown[]): T {
  const [, slot] = cell();
  if (!('value' in slot) || moved(slot.deps, deps)) { slot.value = make(); slot.deps = deps; }
  return slot.value as T;
}

export const useCallback = <T>(callback: T, deps: readonly unknown[]): T => useMemo(() => callback, deps);

export function useRef<T>(initial: T): { current: T } {
  const [, slot] = cell();
  if (!('value' in slot)) slot.value = { current: initial };
  return slot.value as { current: T };
}

export function useEffect(effect: () => void | (() => void), deps?: readonly unknown[]): void {
  const [root, slot] = cell();
  if (slot.deps && !moved(slot.deps, deps)) return;
  slot.deps = deps;
  root.effects.push(() => { slot.cleanup?.(); slot.cleanup = effect() ?? undefined; });
}
export const useLayoutEffect = useEffect;

export interface HookRender<T> {
  readonly current: T;
  /** Lets started promises land, then re-runs until state stops changing. */
  settle(): Promise<void>;
  rerender(next: () => T): Promise<void>;
}

export async function renderHook<T>(hook: () => T): Promise<HookRender<T>> {
  const root: Root = { cells: [], cursor: 0, effects: [], dirty: true };
  let run = hook, current: T | undefined;
  const settle = async () => {
    for (let pass = 0; pass < 50; pass += 1) {
      await new Promise((resolve) => setTimeout(resolve, 0));
      if (!root.dirty) return;
      root.dirty = false; root.cursor = 0; active = root;
      try { current = run(); } finally { active = null; }
      for (const effect of root.effects.splice(0)) effect();
    }
    throw new Error('hook did not settle in 50 passes');
  };
  await settle();
  return { get current() { return current as T; }, settle, rerender: async (next) => { run = next; root.dirty = true; await settle(); } };
}
