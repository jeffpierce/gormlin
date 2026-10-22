import { useRef, useState } from 'react';

export function createReviewControlFlight(changed: () => void) {
  const active = new Set<string>();
  return {
    busy: (key: string) => active.has(key),
    begin: (key: string) => {
      if (active.has(key)) return false;
      active.add(key); changed(); return true;
    },
    end: (key: string) => { if (active.delete(key)) changed(); },
  };
}

/** Duplicate clicks share one control key; unrelated controls stay independent. */
export function useReviewControlFlight() {
  const [, changed] = useState(0);
  const flight = useRef<ReturnType<typeof createReviewControlFlight>>();
  flight.current ??= createReviewControlFlight(() => changed((value) => value + 1));
  return flight.current;
}
