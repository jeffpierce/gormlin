import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { FileOpenMode } from '../bridge/generated/fileOpen.gen';
import type { LocalFileActions } from './LocalFileAnchor';
import { fileName, type LocalFileTarget } from './localFileLink';
import { fileKindOf } from './localFileKinds';
import { typedErrorOf } from './transcriptModel';

/**
 * Opens the local files someone clicks. Whatever Gormlin can show it shows
 * itself: Markdown in the document view, images and pages in a Browser tab
 * (opened through the same path as a web link). Anything else goes to the
 * editor set in Admin, or the system's default app. A refusal is reported the
 * way a failed web link is.
 */
export function useLocalFiles({ client, openLink, showDocument, reportError, announce }: {
  client: HostClient;
  openLink: (url: string) => void;
  showDocument: () => void;
  reportError: (message: string | null) => void;
  announce: (priority: 'polite' | 'assertive', message: string) => void;
}) {
  const [trail, setTrail] = useState<readonly LocalFileTarget[]>([]);
  const latest = useRef({ client, openLink, showDocument, reportError, announce });
  useLayoutEffect(() => { latest.current = { client, openLink, showDocument, reportError, announce }; });
  const request = useCallback((target: LocalFileTarget, mode: FileOpenMode) => {
    const { client, reportError, announce } = latest.current;
    const fail = (message: string): void => { reportError(message); announce('assertive', message); };
    const fallback = `Gormlin could not open ${fileName(target.path)}.`;
    void client.openFile({ path: target.path, mode, ...(target.line === undefined ? {} : { line: target.line }) }).then((reply) => {
      if (!reply.ok) { fail(reply.message || fallback); return; }
      reportError(null);
      if (mode === 'browser' && reply.url) latest.current.openLink(reply.url);
      else announce('polite', `Opened ${reply.name} in your editor.`);
    }).catch((error: unknown) => fail(typedErrorOf(error)?.message ?? fallback));
  }, []);
  const open = useCallback((target: LocalFileTarget) => {
    const kind = fileKindOf(target.path);
    if (kind !== 'document') { request(target, kind); return; }
    latest.current.reportError(null);
    setTrail((previous) => [...previous.slice(-49), target]);
    latest.current.showDocument();
  }, [request]);
  const edit = useCallback((target: LocalFileTarget) => request(target, 'editor'), [request]);
  const image = useCallback(async (path: string): Promise<string> => {
    const reply = await latest.current.client.openFile({ path, mode: 'image' });
    if (!reply.ok || !reply.url) throw new Error(reply.message || `${fileName(path)} could not be shown.`);
    return reply.url;
  }, []);
  const back = useCallback(() => setTrail((previous) => previous.slice(0, -1)), []);
  const actions = useMemo<LocalFileActions>(() => ({ open, edit, image }), [open, edit, image]);
  const shown = trail.length === 0 ? null : trail[trail.length - 1];
  return { actions, document: shown, documentName: shown === null ? '' : fileName(shown.path), canGoBack: trail.length > 1, back };
}
