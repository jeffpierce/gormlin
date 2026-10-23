import { createContext, memo, useContext, type MouseEvent, type ReactNode } from 'react';
import Markdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import type { BrowserAnswerSource } from './browserAnswerSources';
import { normalizeAnswerLink } from './browserAnswerSources';
import { CAVEAT_CLASS, remarkCaveatBlockquote } from './browserAnswerCaveat';
import './BrowserAnswerMarkdown.css';

const remarkPlugins = [remarkGfm, remarkCaveatBlockquote];

function isCaveatBlockquote(node: unknown): boolean {
  if (typeof node !== 'object' || node === null || !('properties' in node)) return false;
  const properties = (node as { properties?: unknown }).properties;
  if (typeof properties !== 'object' || properties === null || !('className' in properties)) return false;
  const className = (properties as { className?: unknown }).className;
  return Array.isArray(className) && className.includes(CAVEAT_CLASS);
}

export interface BrowserAnswerMarkdownProps {
  readonly text: string;
  readonly sources: readonly BrowserAnswerSource[];
  readonly onOpenLink?: (url: string) => void;
}

function unavailable(children: ReactNode) {
  return <span className="browser-answer-markdown__unsupported" title="Unavailable">{children} <span>(unavailable)</span></span>;
}

function sourceNumber(value: string, sources: readonly BrowserAnswerSource[]): number | null {
  const normalized = normalizeAnswerLink(value);
  if (normalized === null) return null;
  const index = sources.findIndex((source) => normalizeAnswerLink(source.href) === normalized);
  return index < 0 ? null : index + 1;
}

function citation(number: number | null): ReactNode {
  return number === null ? null : <sup className="browser-answer-page__citation" aria-label={`Source ${number}; content not verified by Gormlin`} title="Reference retained from the answer; source content was not verified by Gormlin">{number}</sup>;
}

interface MarkdownRenderContext { readonly sources: readonly BrowserAnswerSource[]; readonly onOpenLink?: (url: string) => void; }
const RenderContext = createContext<MarkdownRenderContext>({ sources: [] });

function MarkdownLink({ children, href, image = false }: { readonly children: ReactNode; readonly href?: string; readonly image?: boolean }): ReactNode {
  const { sources, onOpenLink } = useContext(RenderContext);
  const normalized = href === undefined ? null : normalizeAnswerLink(href);
  if (normalized === null || onOpenLink === undefined) return unavailable(children);
  const number = image ? null : sourceNumber(normalized, sources);
  const activate = (event: MouseEvent<HTMLAnchorElement>): void => {
    if (event.type === 'auxclick' && event.button !== 1) return;
    event.preventDefault(); onOpenLink(normalized);
  };
  return <a href={normalized} onClick={activate} onAuxClick={activate} className="browser-answer-markdown__link">{children}{citation(number)}</a>;
}

const markdownComponents: Components = {
  p: ({ children }) => <p className="browser-answer-markdown__paragraph">{children}</p>,
  strong: ({ children }) => <strong>{children}</strong>,
  em: ({ children }) => <em>{children}</em>,
  del: ({ children }) => <del>{children}</del>,
  h1: ({ children }) => <h1 className="browser-answer-markdown__heading">{children}</h1>,
  h2: ({ children }) => <h2 className="browser-answer-markdown__heading">{children}</h2>,
  h3: ({ children }) => <h3 className="browser-answer-markdown__heading">{children}</h3>,
  h4: ({ children }) => <h4 className="browser-answer-markdown__heading">{children}</h4>,
  h5: ({ children }) => <h5 className="browser-answer-markdown__heading">{children}</h5>,
  h6: ({ children }) => <h6 className="browser-answer-markdown__heading">{children}</h6>,
  ul: ({ children, className }) => <ul className={`browser-answer-markdown__list${className ? ` ${className}` : ''}`}>{children}</ul>,
  ol: ({ children, start, className }) => <ol className={`browser-answer-markdown__list${className ? ` ${className}` : ''}`} start={start}>{children}</ol>,
  blockquote: ({ children, node }) => isCaveatBlockquote(node)
    ? <div className="browser-answer-markdown__caveat" role="note">
        <div className="browser-answer-markdown__caveat-title">ONE CAVEAT I COULD NOT VERIFY</div>
        {children}
      </div>
    : <blockquote className="browser-answer-markdown__quote">{children}</blockquote>,
  code: ({ children, className, node: _node, ...props }) => <code className={`browser-answer-markdown__code${className ? ` ${className}` : ''}`} {...props}>{children}</code>,
  pre: ({ children }) => <pre className="browser-answer-markdown__pre" tabIndex={0} aria-label="Code block" data-context-menu-code="">{children}</pre>,
  table: ({ children }) => <div className="browser-answer-markdown__table" tabIndex={0} aria-label="Markdown table"><table>{children}</table></div>,
  input: ({ checked }) => <input type="checkbox" checked={Boolean(checked)} disabled readOnly aria-label={checked ? 'Completed task' : 'Incomplete task'} />,
  a: ({ children, href }) => <MarkdownLink href={href}>{children}</MarkdownLink>,
  img: ({ alt, src }) => <MarkdownLink href={src} image><span>Image: {alt?.trim() || 'Image'}</span></MarkdownLink>,
};

export const BrowserAnswerMarkdown = memo(function BrowserAnswerMarkdown({ text, sources, onOpenLink }: BrowserAnswerMarkdownProps) {
  return <RenderContext.Provider value={{ sources, onOpenLink }}><div className="browser-answer-markdown"><Markdown remarkPlugins={remarkPlugins} skipHtml components={markdownComponents}>{text}</Markdown></div></RenderContext.Provider>;
});

export default BrowserAnswerMarkdown;
