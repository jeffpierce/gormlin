import { createContext, useContext, type MouseEvent, type ReactNode } from 'react';
import { defaultUrlTransform } from 'react-markdown';
import { localFileTarget, type LocalFileTarget } from './localFileLink';
import { localFileLabel } from './localFileKinds';

/** What the shell does with a local file someone clicks, provided once for chat, Board panes and documents. */
export interface LocalFileActions {
  /** Markdown opens in the document view, images and pages in a Browser tab, anything else in the editor. */
  readonly open: (target: LocalFileTarget) => void;
  /** Always the editor set in Admin, or the system's default app. */
  readonly edit: (target: LocalFileTarget) => void;
  /** An image's data: URL, for a document that draws it. */
  readonly image: (path: string) => Promise<string>;
}

export const LocalFileContext = createContext<LocalFileActions | null>(null);

/** react-markdown blanks drive-letter and file: targets; a full local path is kept so its link can open it. */
export function keepLocalFileURL(url: string): string {
  return localFileTarget(url) !== null ? url : defaultUrlTransform(url);
}

/** The href is only what a hover shows; a click goes through the host, which checks and resolves the path. */
function displayHref(path: string): string {
  return encodeURI(`file:///${path.replace(/\\/g, '/').replace(/^\/+/, '')}`);
}

/** A link to a local file. Its name and tooltip say what a click does. */
export function LocalFileAnchor({ target, children, className }: { readonly target: LocalFileTarget; readonly children: ReactNode; readonly className?: string }) {
  const actions = useContext(LocalFileContext);
  if (actions === null) return <span title="Opening files is unavailable here.">{children}</span>;
  const label = localFileLabel(target.path);
  const open = (event: MouseEvent<HTMLAnchorElement>): void => { event.preventDefault(); actions.open(target); };
  return <a href={displayHref(target.path)} title={label} aria-label={label} className={className} onClick={open}
    onAuxClick={(event) => { if (event.button === 1) open(event); }}>{children}</a>;
}
