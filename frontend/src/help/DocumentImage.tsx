import { useContext, useEffect, useState } from 'react';
import { LocalFileAnchor, LocalFileContext } from '../shell/LocalFileAnchor';
import { fileName, type LocalFileTarget } from '../shell/localFileLink';

interface Shown { readonly path: string; readonly src?: string; readonly error?: string }

/**
 * An image a local document draws, read by the host within its size bound and
 * shown from a data: URL. Until it arrives, or when it cannot be shown, the
 * image's text stands in with the reason as its tooltip. A click opens the
 * image in a Browser tab.
 */
export function DocumentImage({ target, alt }: { readonly target: LocalFileTarget; readonly alt: string }) {
  const actions = useContext(LocalFileContext);
  const [shown, setShown] = useState<Shown | null>(null);
  useEffect(() => {
    if (actions === null) return undefined;
    let live = true;
    actions.image(target.path).then(
      (src) => { if (live) setShown({ path: target.path, src }); },
      (error: unknown) => { if (live) setShown({ path: target.path, error: error instanceof Error ? error.message : `${fileName(target.path)} could not be shown.` }); });
    return () => { live = false; };
  }, [actions, target.path]);
  const current = shown?.path === target.path ? shown : null;
  return <LocalFileAnchor target={target} className="help__imagelink">
    {current?.src ? <img className="help__image" src={current.src} alt={alt} /> : <span className="help__deadlink" title={current?.error}>Image: {alt}</span>}
  </LocalFileAnchor>;
}
