const shellNoticeEvent = 'gormlin:shell-context-menu-notice';

export function publishShellContextMenuNotice(message: string | null): void {
  if (typeof window === 'undefined') return;
  window.dispatchEvent(new CustomEvent(shellNoticeEvent, { detail: message }));
}

export function subscribeShellContextMenuNotice(listener: (message: string | null) => void): () => void {
  const onNotice = (event: Event): void => {
    if (event instanceof CustomEvent && (typeof event.detail === 'string' || event.detail === null))
      listener(event.detail);
  };
  window.addEventListener(shellNoticeEvent, onNotice);
  return () => window.removeEventListener(shellNoticeEvent, onNotice);
}
