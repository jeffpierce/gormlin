import { useState } from 'react';
import type { ComposerImage } from './composerTypes';
import type { useConversationControllers } from './useConversationControllers';
import './DetachedDraftRecovery.css';

type Host = ReturnType<typeof useConversationControllers>;

function FileRecovery({ images }: { images: readonly ComposerImage[] }) {
  const [error, setError] = useState('');
  return <>{images.map((image) => <div key={image.id}>
    <span>{image.filename}</span>{' '}
    {image.fileSource === 'local' && image.file.size === image.size ? <button type="button" aria-label={`Save attachment ${image.filename}`} onClick={() => {
      try {
        const url = URL.createObjectURL(image.file);
        const link = document.createElement('a'); link.href = url; link.download = image.filename; link.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000); setError('');
      } catch { setError('The attachment could not be saved. Open the original conversation to try again.'); }
    }}>Save attachment</button> : <span>Open the original conversation to recover this attachment.</span>}
  </div>)}{error && <p role="alert">{error}</p>}</>;
}

/** Local recovery remains available for the life of this window, even if a target disappears. */
export function DetachedDraftRecovery({ host }: { host: Host }) {
  const [error, setError] = useState('');
  const locals = host.inbox.detached(host.activeId);
  if (!locals.length && !host.recoverableDrafts.length) return null;
  const open = (id: string) => { void host.resume(id).then(() => setError('')).catch((cause: unknown) =>
    setError(cause instanceof Error ? cause.message : 'The conversation could not be opened.')); };
  const copy = (text: string) => {
    if (!host.appendDraft(text)) { setError('Open a conversation before copying text to its composer.'); return; }
    setError('Text copied to the current composer. Nothing was sent.');
  };
  return <details className="detachedDraftRecovery"><summary>Messages and drafts in other conversations ({locals.length + host.recoverableDrafts.length})</summary>
    <p>These local copies are available while this window remains open. Open the original conversation for message actions.</p>
    {host.recoverableDrafts.map((draft) => <section key={`draft:${draft.id}`} aria-label={`Draft in ${draft.title}`}>
      <p>Unsent draft in {draft.title}</p>{draft.draft && <><pre>{draft.draft}</pre><button type="button" onClick={() => copy(draft.draft)}>Copy text to current composer</button></>}
      <FileRecovery images={draft.images} /><button type="button" onClick={() => open(draft.id)}>Open conversation</button>
    </section>)}
    {locals.map(({ chip, images, saved }) => {
      const text = chip.item.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n');
      return <section key={chip.item.item_id} aria-label={`Message in conversation ${chip.item.conversation_id}`}>
        <p>{saved ? 'Message saved in a continued conversation.' : chip.error ?? 'Message pending.'}</p>
        {text && <><pre>{text}</pre>{(chip.held || chip.restorable) && <button type="button" onClick={() => copy(text)}>Copy text to current composer</button>}</>}
        <FileRecovery images={images} /><button type="button" onClick={() => open(chip.item.conversation_id)}>Open conversation</button>
      </section>;
    })}
    <p role="status" aria-live="polite">{error}</p>
  </details>;
}
