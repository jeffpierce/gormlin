import { memo, useMemo, type ReactNode } from 'react';
import Markdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import type { HelpPage } from './helpPages';
import { HELP_PAGES } from './helpPages';
import { keepLocalFileURL } from '../shell/LocalFileAnchor';

export interface HelpMarkdownProps {
  readonly page: HelpPage;
  /** In-manual link (another page, or an anchor on this one). */
  readonly onNavigate: (pageId: string, anchor: string | null) => void;
  /** Absolute http(s) link: opened by the shell in a Browser tab, never by navigating the shell itself. */
  readonly onOpenLink?: (url: string) => void;
  /** A local document's own links and images; when set, links are not read as manual pages. */
  readonly renderLink?: (href: string | undefined, children: ReactNode) => ReactNode;
  readonly renderImage?: (src: string | undefined, alt: string) => ReactNode;
}

const PAGE_LINK = /^(?:\.\/)?([a-z0-9-]+)\.md(?:#(.+))?$/;

export function httpURL(value: string | undefined): string | null {
  if (!value) return null;
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch { return null; }
}

function unavailable(children: ReactNode, why: string) {
  return <span className="help__deadlink" title={why}>{children}</span>;
}

export const HelpMarkdown = memo(function HelpMarkdown({ page, onNavigate, onOpenLink, renderLink, renderImage }: HelpMarkdownProps) {
  const components = useMemo<Components>(() => {
    const heading = (Tag: 'h1' | 'h2' | 'h3' | 'h4'): Components['h1'] => ({ children, node }) => {
      const line = node?.position?.start.line;
      const slug = line === undefined ? undefined : page.slugByLine.get(line);
      return <Tag id={slug} tabIndex={-1} className="help__heading">{children}</Tag>;
    };
    return {
      h1: heading('h1'), h2: heading('h2'), h3: heading('h3'), h4: heading('h4'),
      table: ({ children }) => <div className="help__table" tabIndex={0} role="region" aria-label="Table, scrollable"><table>{children}</table></div>,
      pre: ({ children }) => <pre className="help__code" tabIndex={0}>{children}</pre>,
      img: ({ alt, src }) => renderImage ? renderImage(src, alt?.trim() || 'Image') : <span className="help__deadlink">Image: {alt?.trim() || 'untitled'}</span>,
      a: ({ children, href }) => {
        if (href !== undefined && href.startsWith('#')) {
          const anchor = decodeURIComponent(href.slice(1));
          return <a href={href} onClick={(event) => { event.preventDefault(); onNavigate(page.id, anchor); }}>{children}</a>;
        }
        if (renderLink) return renderLink(href, children);
        const target = href === undefined ? null : PAGE_LINK.exec(href);
        if (target !== null && HELP_PAGES.some((candidate) => candidate.id === target[1])) {
          const id = target[1];
          const anchor = target[2] === undefined ? null : decodeURIComponent(target[2]);
          return <a href={`#${id}`} onClick={(event) => { event.preventDefault(); onNavigate(id, anchor); }}>{children}</a>;
        }
        const url = httpURL(href);
        if (url !== null && onOpenLink !== undefined) {
          return <a href={url} data-context-menu-link={url} onClick={(event) => { event.preventDefault(); onOpenLink(url); }}>{children}</a>;
        }
        return unavailable(children, 'This link does not point to a page of the manual.');
      },
    };
  }, [page, onNavigate, onOpenLink, renderLink, renderImage]);
  return <div className="help__prose"><Markdown remarkPlugins={[remarkGfm]} skipHtml urlTransform={keepLocalFileURL} components={components}>{page.markdown}</Markdown></div>;
});
