import { useEffect, useLayoutEffect, useState } from 'react';
import type { ArtifactDocument } from './artifactDocument';
import { artifactPreviewDocument } from './artifactDocument';
import { TranscriptMarkdown } from './TranscriptMarkdown';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

function MermaidArtifact({ document }: { readonly document: ArtifactDocument }) {
  const [svg, setSvg] = useState(''); const [failure, setFailure] = useState('');
  useEffect(() => {
    let active = true;
    void import('mermaid').then(async ({ default: mermaid }) => {
      if (!active) return undefined;
      mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'neutral' });
      return mermaid.render(`artifact-${document.digest.slice(0, 16)}`, document.content);
    }).then((result) => {
      if (!result) return;
      if (active) setSvg(result.svg);
    }).catch(() => {
      if (!active) return;
      setFailure('Mermaid syntax could not be rendered.');
      reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: 'chat', cause: 'mermaid_parse_failed', fields: { digest: document.digest, size: document.size, kind: document.kind, conversation: document.conversation, operation_id: document.operation_id } });
    });
    return () => { active = false; };
  }, [document]);
  if (failure) return <p role="alert">ERR-ARTIFACT-RENDER: {failure}</p>;
  return svg ? <iframe title={document.title} name="gormlin-artifact-preview" sandbox="" referrerPolicy="no-referrer" srcDoc={artifactPreviewDocument(svg, 'svg')} /> : <p role="status">Rendering diagram…</p>;
}

export function ArtifactPanel({ document, onClose }: { readonly document: ArtifactDocument | null; readonly onClose: () => void }) {
  const [failure, setFailure] = useState('');
  useLayoutEffect(() => {
    setFailure(''); if (!document) return;
    const onMessage = (event: MessageEvent): void => {
      const frame = window.document.querySelector<HTMLIFrameElement>('.artifactPanel iframe');
      if (event.source !== frame?.contentWindow || event.data?.type !== 'gormlin-artifact-error') return;
      setFailure('The artifact page reported a script error.');
      reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: 'chat', cause: 'page_script_exception', fields: { digest: document.digest, size: document.size, kind: document.kind, conversation: document.conversation, operation_id: document.operation_id } });
    };
    const onBlockedNavigation = (): void => setFailure('The artifact attempted to navigate away and was blocked.');
    window.addEventListener('message', onMessage);
    window.addEventListener('gormlin-artifact-navigation-blocked', onBlockedNavigation);
    return () => {
      window.removeEventListener('message', onMessage);
      window.removeEventListener('gormlin-artifact-navigation-blocked', onBlockedNavigation);
    };
  }, [document]);
  if (!document) return null;
  return <aside className="artifactPanel" aria-label="Artifact preview">
    <header><div><strong>{document.title}</strong><span>{document.kind.toUpperCase()} · v{document.version}</span></div><button type="button" onClick={onClose} aria-label="Close artifact">Close</button></header>
    {failure && <p role="alert">ERR-ARTIFACT-RENDER: {failure}</p>}
    {document.kind === 'html' || document.kind === 'svg'
      ? <iframe title={document.title} name="gormlin-artifact-preview" sandbox="allow-scripts" referrerPolicy="no-referrer" srcDoc={artifactPreviewDocument(document.content, document.kind)} onLoad={() => reportActiveUIEvent({ level: 'info', event: 'artifact.served', surface: 'chat', fields: { digest: document.digest, size: document.size, kind: document.kind, conversation: document.conversation, operation_id: document.operation_id } })} />
      : document.kind === 'markdown' ? <div className="artifactPanel__text"><TranscriptMarkdown text={document.content} /></div>
        : <MermaidArtifact document={document} />}
  </aside>;
}
