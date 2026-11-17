import { useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { HostClient } from '../bridge/client';
import type { FileOpenReply } from '../bridge/generated/fileOpen.gen';
import { HelpMarkdown, httpURL } from './HelpMarkdown';
import { parsePage } from './helpPages';
import { DocumentImage } from './DocumentImage';
import { LocalFileAnchor, LocalFileContext } from '../shell/LocalFileAnchor';
import { documentFileTarget, fileFolder, fileName, type LocalFileTarget } from '../shell/localFileLink';
import { isImageFile } from '../shell/localFileKinds';
import { typedErrorOf } from '../shell/transcriptModel';
import '../primitives/target-size/target-size.css';
import './help.css';

interface Loaded { readonly path: string; readonly reply: FileOpenReply | null; readonly error?: string }

export interface DocumentViewProps {
  readonly client: HostClient;
  readonly target: LocalFileTarget;
  readonly canGoBack: boolean;
  readonly onBack: () => void;
  /** Opens a web link in a Browser tab, as a chat link does. */
  readonly onOpenLink: (url: string) => void;
}

/**
 * A local Markdown document rendered with the manual's renderer. The bar holds
 * Back (after following a link to another document), the file name with its
 * full path as the tooltip, and Open in editor. Links to other documents open
 * here; images draw in place.
 */
export function DocumentView({ client, target, canGoBack, onBack, onOpenLink }: DocumentViewProps) {
  const actions = useContext(LocalFileContext);
  const articleRef = useRef<HTMLElement | null>(null);
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  useEffect(() => {
    let live = true;
    client.openFile({ path: target.path, mode: 'document' }).then(
      (reply) => { if (live) setLoaded({ path: target.path, reply }); },
      (error: unknown) => { if (live) setLoaded({ path: target.path, reply: null, error: typedErrorOf(error)?.message ?? 'The document could not be read.' }); });
    return () => { live = false; };
  }, [client, target]);
  const current = loaded?.path === target.path ? loaded : null;
  const reply = current?.reply ?? null;
  const name = reply?.name || fileName(target.path);
  const fullPath = reply?.path || target.path;
  const folder = fileFolder(fullPath);
  const page = useMemo(() => reply?.ok ? parsePage(name, reply.text ?? '') : null, [reply, name]);

  // A link's line is honoured as far as the heading it falls under.
  useEffect(() => {
    const article = articleRef.current;
    if (article === null || page === null) return;
    const line = target.line;
    const heading = line === undefined ? undefined : [...page.headings].reverse().find((entry) => entry.line <= line);
    const element = heading === undefined ? null : document.getElementById(heading.slug);
    if (element !== null && article.contains(element)) element.scrollIntoView({ block: 'start' });
    else article.scrollTop = 0;
  }, [page, target.line]);

  const navigate = useCallback((_page: string, anchor: string | null) => {
    const element = anchor === null ? null : document.getElementById(anchor);
    if (element !== null && articleRef.current?.contains(element)) {
      element.scrollIntoView({ block: 'start' });
      element.focus({ preventScroll: true });
    }
  }, []);
  const renderLink = useCallback((href: string | undefined, children: ReactNode) => {
    const url = httpURL(href);
    if (url !== null) return <a href={url} onClick={(event) => { event.preventDefault(); onOpenLink(url); }}>{children}</a>;
    const file = documentFileTarget(href, folder);
    if (file !== null) return <LocalFileAnchor target={file}>{children}</LocalFileAnchor>;
    return <span className="help__deadlink" title="Only web links and file paths can be opened.">{children}</span>;
  }, [folder, onOpenLink]);
  const renderImage = useCallback((src: string | undefined, alt: string) => {
    // A web image follows chat's rule: it is not fetched into the app; its link opens it in a Browser tab.
    const url = httpURL(src);
    if (url !== null) return <a href={url} onClick={(event) => { event.preventDefault(); onOpenLink(url); }}>Image: {alt}</a>;
    const file = documentFileTarget(src, folder);
    return file !== null && isImageFile(file.path) ? <DocumentImage target={file} alt={alt} /> : <span className="help__deadlink">Image: {alt}</span>;
  }, [folder, onOpenLink]);

  const body = current === null ? <p className="help__note" role="status">Opening {name}…</p>
    : page !== null ? <HelpMarkdown page={page} onNavigate={navigate} onOpenLink={onOpenLink} renderLink={renderLink} renderImage={renderImage} />
      : <p className="help__note" role="alert">{current.error ?? reply?.message ?? `${name} could not be shown.`}</p>;
  return (
    <div className="help" role="region" aria-label={name}>
      <article ref={articleRef} className="help__page" aria-label={name} tabIndex={-1}>
        <div className="help__bar">
          {canGoBack ? <button type="button" className="help__back target-size" onClick={onBack}>Back</button> : null}
          <span className="help__docTitle" title={fullPath}>{name}</span>
          <button type="button" className="help__back target-size" disabled={actions === null}
            onClick={() => actions?.edit(target.line === undefined ? { path: fullPath } : { path: fullPath, line: target.line })}>Open in editor</button>
        </div>
        {body}
      </article>
    </div>
  );
}
