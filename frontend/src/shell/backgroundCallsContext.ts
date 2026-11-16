import { createContext, useContext } from 'react';
import type { BackgroundCallsValue } from './useBackgroundCalls';

/** The shell's one "Run in background" owner; absent outside the shell (nothing is then offered). */
export const BackgroundCallsContext = createContext<BackgroundCallsValue | null>(null);

export function useBackgroundCallsContext(): BackgroundCallsValue | null {
  return useContext(BackgroundCallsContext);
}
