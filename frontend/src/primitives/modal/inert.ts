interface BackgroundRecord {
  element: HTMLElement;
  inert: boolean;
  ariaHidden: string | null;
  pointerEvents: string;
}

// The live regions sit under body so that a hold or a failure is still
// announced while a modal is open (shell/Announcer.tsx); they stay live here.
const ANNOUNCER_ROOT = 'data-gormlin-announcer-root';

export function makeBackgroundInert(portalHost: HTMLElement): () => void {
  const bodyChildren = Array.from(document.body.children).filter(
    (element): element is HTMLElement =>
      element instanceof HTMLElement && element !== portalHost &&
      !element.hasAttribute(ANNOUNCER_ROOT),
  );
  const records: BackgroundRecord[] = bodyChildren.map((element) => ({
    element,
    inert: element.inert,
    ariaHidden: element.getAttribute('aria-hidden'),
    pointerEvents: element.style.pointerEvents,
  }));
  const supportsInert =
    typeof HTMLElement !== 'undefined' && 'inert' in HTMLElement.prototype;

  for (const record of records) {
    if (supportsInert) {
      record.element.inert = true;
    } else {
      // Fallback for browsers without inert: hide the background from
      // assistive technology and block pointer hit testing. The focusin
      // guard in Modal closes the remaining programmatic-focus gap, and this
      // cleanup restores the original attributes and inline style.
      record.element.setAttribute('aria-hidden', 'true');
      record.element.style.pointerEvents = 'none';
    }
  }

  return () => {
    for (const record of records) {
      if (supportsInert) {
        record.element.inert = record.inert;
      } else {
        if (record.ariaHidden === null) {
          record.element.removeAttribute('aria-hidden');
        } else {
          record.element.setAttribute('aria-hidden', record.ariaHidden);
        }
        record.element.style.pointerEvents = record.pointerEvents;
      }
    }
  };
}
