/**
 * Minimum interactive target size from WCAG 2.2 SC 2.5.8 and the Gormlin
 * compact-density contract.
 */
export const TARGET_SIZE_MIN = 44;

/**
 * Candidate selectors are intentionally broad. The semantic filter below
 * removes disabled controls and non-interactive ARIA roles while retaining
 * custom controls that use a positive tabindex.
 */
const ACTIONABLE_CANDIDATE_SELECTOR = [
  'button',
  'a',
  'input',
  'select',
  'textarea',
  'summary',
  '[role]',
  '[tabindex]',
  '[contenteditable]',
].join(', ');

const INTERACTIVE_ROLES = new Set([
  'button',
  'checkbox',
  'combobox',
  'gridcell',
  'link',
  'listbox',
  'menuitem',
  'menuitemcheckbox',
  'menuitemradio',
  'option',
  'radio',
  'scrollbar',
  'slider',
  'spinbutton',
  'switch',
  'tab',
  'treeitem',
]);

export interface TargetSizeViolation {
  readonly element: HTMLElement;
  readonly selector: string;
  readonly width: number;
  readonly height: number;
}

/** The typed list returned by the development audit. */
export type TargetSizeAuditReport = TargetSizeViolation[];

/**
 * Audit actionable descendants of a DOM subtree.
 *
 * The function is deliberately side-effect free and defensive: a diagnostic
 * must not be able to take down the UI, and callers can decide how to surface
 * the returned violations in their development tooling.
 */
export function auditTargetSizes(
  root: ParentNode | null | undefined = getDocumentRoot(),
): TargetSizeAuditReport {
  const violations: TargetSizeAuditReport = [];

  if (root === null || root === undefined) {
    return violations;
  }

  try {
    const elements = collectActionableElements(root);

    for (const element of elements) {
      try {
        const bounds = element.getBoundingClientRect();

        if (bounds.width < TARGET_SIZE_MIN || bounds.height < TARGET_SIZE_MIN) {
          violations.push({
            element,
            selector: getTargetSizeSelector(element),
            width: bounds.width,
            height: bounds.height,
          });
        }
      } catch {
        // A detached or cross-realm element can fail measurement. Auditing is
        // best effort and must never interfere with the running application.
      }
    }
  } catch {
    // A hostile or partially constructed DOM must not make this helper throw.
  }

  return violations;
}

/**
 * Build a stable, human-readable CSS selector for an audit entry.
 * Exported so development tooling can use the same selector format when it
 * needs to focus or annotate a reported element.
 */
export function getTargetSizeSelector(element: Element): string {
  try {
    const segments: string[] = [];
    let current: Element | null = element;

    while (current !== null) {
      const tagName = current.localName || current.tagName.toLowerCase() || '*';
      let segment = tagName;

      if (current.id !== '') {
        segment += `#${escapeCssIdentifier(current.id)}`;
      } else {
        for (const className of Array.from(current.classList).filter(Boolean).slice(0, 2)) {
          segment += `.${escapeCssIdentifier(className)}`;
        }

        const parent = current.parentElement;
        if (parent !== null) {
          const sameTagSiblings = Array.from(parent.children).filter(
            (sibling) => sibling.localName === current?.localName,
          );
          const siblingIndex = sameTagSiblings.indexOf(current) + 1;

          if (sameTagSiblings.length > 1 && siblingIndex > 0) {
            segment += `:nth-of-type(${siblingIndex})`;
          }
        }
      }

      segments.unshift(segment);
      current = current.parentElement;
    }

    return segments.join(' > ') || '<unknown>';
  } catch {
    return '<unknown>';
  }
}

function collectActionableElements(root: ParentNode): HTMLElement[] {
  const elements: HTMLElement[] = [];
  const rootElement = asElement(root);

  if (rootElement !== null && isActionableElement(rootElement)) {
    elements.push(rootElement as HTMLElement);
  }

  try {
    for (const element of root.querySelectorAll<HTMLElement>(ACTIONABLE_CANDIDATE_SELECTOR)) {
      if (isActionableElement(element)) {
        elements.push(element);
      }
    }
  } catch {
    // querySelectorAll is wrapped because this function is also used by
    // diagnostics against synthetic or cross-realm DOM implementations.
  }

  return elements;
}

function isActionableElement(element: Element): boolean {
  try {
    if (element.hasAttribute('disabled')) {
      return false;
    }

    if (element.getAttribute('aria-disabled')?.trim().toLowerCase() === 'true') {
      return false;
    }

    const tagName = element.localName?.toLowerCase() ?? '';

    if (tagName === 'button' || tagName === 'select' || tagName === 'textarea' || tagName === 'summary') {
      return true;
    }

    if (tagName === 'a' && element.hasAttribute('href')) {
      return true;
    }

    if (tagName === 'input') {
      return element.getAttribute('type')?.trim().toLowerCase() !== 'hidden';
    }

    const role = element.getAttribute('role')?.trim().toLowerCase().split(/\s+/, 1)[0];
    if (role !== undefined && INTERACTIVE_ROLES.has(role)) {
      return true;
    }

    const tabindex = element.getAttribute('tabindex');
    if (tabindex !== null && tabindex.trim() !== '') {
      const tabindexValue = Number(tabindex.trim());
      if (Number.isInteger(tabindexValue) && tabindexValue >= 0) {
        return true;
      }
    }

    const contentEditable = element.getAttribute('contenteditable')?.trim().toLowerCase();
    return contentEditable === '' || contentEditable === 'true' || contentEditable === 'plaintext-only';
  } catch {
    return false;
  }
}

function asElement(root: ParentNode): Element | null {
  try {
    return (root as Node).nodeType === 1 ? (root as Element) : null;
  } catch {
    return null;
  }
}

function getDocumentRoot(): ParentNode | null {
  try {
    return typeof document === 'undefined' ? null : document;
  } catch {
    return null;
  }
}

function escapeCssIdentifier(value: string): string {
  try {
    if (typeof CSS !== 'undefined' && typeof CSS.escape === 'function') {
      return CSS.escape(value);
    }
  } catch {
    // Use the conservative fallback below when CSS.escape is unavailable.
  }

  return value.replace(/[^a-zA-Z0-9_-]/g, (character) => `\\${character}`);
}
