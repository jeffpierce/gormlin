import type { ReactElement } from 'react';
import './BrowserSecure.css';

/**
 * Stands where a secure tab's page would be while its window cannot be kept
 * out of screen capture. The page itself is not shown underneath: the native
 * side withheld it, and the sentence comes from the host as it is.
 */
export function BrowserSecureCaptureWithheld({ message }: { readonly message: string }): ReactElement {
  return <section className="browser-secure-capture-withheld" role="alert" aria-label="Secure page not shown">
    <p>{message}</p>
  </section>;
}
