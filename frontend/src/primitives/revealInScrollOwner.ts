/**
 * Scrolls only the nearest panel that scrolls; scrollIntoView moves every ancestor, the clipped page too. It brings the
 * target to the panel's top when the target starts outside it, or always with toTop.
 */
export const revealInNearestScrollOwner = (target: HTMLElement, toTop = false): void => {
  if (typeof window === 'undefined') return;
  let owner = target.parentElement;
  while (owner !== null && owner.tagName !== 'BODY' && owner.tagName !== 'HTML') {
    const style = window.getComputedStyle(owner);
    if ((style.overflowY === 'auto' || style.overflowY === 'scroll') && owner.scrollHeight > owner.clientHeight) {
      const targetRect = target.getBoundingClientRect(); const ownerRect = owner.getBoundingClientRect();
      const viewportTop = ownerRect.top + owner.clientTop; const viewportBottom = viewportTop + owner.clientHeight;
      if (toTop || targetRect.top < viewportTop || targetRect.top > viewportBottom) owner.scrollTop += targetRect.top - viewportTop;
      return;
    }
    owner = owner.parentElement;
  }
};
