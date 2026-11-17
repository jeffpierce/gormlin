import { memo, type ReactNode } from 'react';
import Markdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { remarkSoftBreaks } from './remarkSoftBreaks';
import { TranscriptCodeBlock } from './TranscriptCodeBlock';
import { LocalFileAnchor, keepLocalFileURL } from './LocalFileAnchor';
import { localFileTarget } from './localFileLink';
import './TranscriptMarkdown.css';

export interface TranscriptMarkdownProps {
  readonly text: string;
  readonly onOpenLink?: (url: string) => void;
}

function safeHttpURL(value: string | undefined): string | null {
  if (!value) return null;
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch {
    return null;
  }
}

function unavailableLink(children: ReactNode, title: string) {
  return <span className="gormlinTranscriptMarkdown__unsupported" title={title}>{children} <span>(unavailable)</span></span>;
}

const markdownComponents: Components = {
  p: ({ children }) => <p className="gormlinTranscriptMarkdown__paragraph">{children}</p>,
  strong: ({ children }) => <strong className="gormlinTranscriptMarkdown__strong">{children}</strong>,
  em: ({ children }) => <em>{children}</em>,
  del: ({ children }) => <del>{children}</del>,
  h1: ({ children }) => <h1 className="gormlinTranscriptMarkdown__heading">{children}</h1>,
  h2: ({ children }) => <h2 className="gormlinTranscriptMarkdown__heading">{children}</h2>,
  h3: ({ children }) => <h3 className="gormlinTranscriptMarkdown__heading">{children}</h3>,
  h4: ({ children }) => <h4 className="gormlinTranscriptMarkdown__heading">{children}</h4>,
  h5: ({ children }) => <h5 className="gormlinTranscriptMarkdown__heading">{children}</h5>,
  h6: ({ children }) => <h6 className="gormlinTranscriptMarkdown__heading">{children}</h6>,
  ul: ({ children, className }) => <ul className={`gormlinTranscriptMarkdown__list ${className ?? ''}`}>{children}</ul>,
  ol: ({ children, start, className }) => <ol className={`gormlinTranscriptMarkdown__list ${className ?? ''}`} start={start}>{children}</ol>,
  blockquote: ({ children }) => <blockquote className="gormlinTranscriptMarkdown__quote">{children}</blockquote>,
  code: ({ children, className, node: _node, ...props }) => <code className={`gormlinTranscriptMarkdown__code${className ? ' gormlinTranscriptMarkdown__code--fenced' : ''}`} {...props}>{children}</code>,
  pre: ({ children }) => <TranscriptCodeBlock>{children}</TranscriptCodeBlock>,
  table: ({ children }) => <div className="gormlinTranscriptMarkdown__table" tabIndex={0} aria-label="Markdown table"><table>{children}</table></div>,
};

/** A web link opens in a Browser tab; a full local file path opens the way that kind of file opens (LocalFileAnchor). */
function transcriptLink(children: ReactNode, href: string | undefined, className: string, onOpenLink: ((url: string) => void) | undefined, image: boolean) {
  const url = safeHttpURL(href);
  if (url === null) {
    const file = localFileTarget(href);
    if (file !== null) return <LocalFileAnchor target={file} className={className}>{children}</LocalFileAnchor>;
    return unavailableLink(children, image ? 'This image has no web address or full file path.' : 'Only web links and full file paths can be opened.');
  }
  if (!onOpenLink) return unavailableLink(children, `${image ? 'Image' : 'Link'} opening is unavailable until the host link action is attached.`);
  return <a href={url} data-context-menu-link={url} onClick={(event) => { event.preventDefault(); onOpenLink(url); }} onAuxClick={(event) => { if (event.button === 1) { event.preventDefault(); onOpenLink(url); } }} className={className}>{children}</a>;
}

export const TranscriptMarkdown = memo(function TranscriptMarkdown({ text, onOpenLink }: TranscriptMarkdownProps) {
  const components: Components = {
    ...markdownComponents,
    a: ({ children, href }) => transcriptLink(children, href, 'gormlinTranscriptMarkdown__link', onOpenLink, false),
    img: ({ alt, src }) => transcriptLink(<span>Image: {alt?.trim() || 'Image'}</span>, src, 'gormlinTranscriptMarkdown__imageLink', onOpenLink, true),
  };
  return <div className="gormlinTranscript__text gormlinTranscriptMarkdown"><Markdown remarkPlugins={[remarkGfm, remarkSoftBreaks]} skipHtml urlTransform={keepLocalFileURL} components={components}>{text}</Markdown></div>;
});
