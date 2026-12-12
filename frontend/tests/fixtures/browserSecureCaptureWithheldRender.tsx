/*
 * Render entry for the secure capture test: the panel that stands in for a
 * secure page whose window could not be kept out of screen capture.
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { BrowserSecureCaptureWithheld } from '../../src/browser/BrowserSecureCaptureWithheld';

export function renderWithheld(message: string): string {
  return renderToStaticMarkup(<BrowserSecureCaptureWithheld message={message} />);
}
