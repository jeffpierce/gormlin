import { attachReceipt, describeFiles } from './composerAttachReceipts';
import { useId, useLayoutEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent, type ReactNode } from 'react';
import '../primitives/focus';
import '../primitives/target-size/target-size.css';
import './a11y.css';
import './Composer.css';
import './ComposerControls.css';
import './ComposerCompact.css';
import './ComposerChip.css';
import type { ComposerBinding } from './composerTypes';
import type { ComposerImage, ImageChooserCapture } from './composerTypes';
import type { ComposerManualRoute, ComposerModelOption } from './useComposerModelOptions';
import type { RouteModelChoice } from './routeModelChoice';
import type { EffortChoice } from '../bridge/modelCapabilities';
import { ComposerImageChips } from './ComposerImageChips';
import { ComposerChipView, EffortChipSelect, BindingChipSelect } from './ComposerChips';
import { AccessChip } from './AccessChip';
import { ImageOutputChip } from './ImageOutputChip';
import { SlashMenu } from './SlashMenu';
import { useSlashMenu } from './useSlashMenu';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';

export type { ComposerProps, ComposerFocusObservation } from './composerInterface';
import { clipboardImages, DEFAULT_PLACEHOLDER, imageInputNotes, MAX_TEXTAREA_HEIGHT_PX, type ComposerProps, type ComposerFocusObservation } from './composerInterface';
import { ComposerQueueJump } from './ComposerQueueJump';

const INTERRUPT_HINT = 'Enter queues; Ctrl or Cmd+Enter sends now and interrupts.';

export function Composer({
  onSend,
  onStop,
  besideSend,
  fieldNote,
  inbox,
  modelLabel,
  effortLevel,
  effortOverride,
  effortSource,
  effortOptions = [],
  onEffortChange,
  effortBusy = false,
  effortError = null,
  accessTier,
  accessDefaultTier = null,
  onAccessTierChange,
  accessBusy = false,
  accessError = null,
  noHost,
  onAttach,
  onImageFiles,
  onImagePasteFeedback,
  images = [],
  onRemoveImage,
  imageImportAvailable = false,
  imageInput,
  placeholder = DEFAULT_PLACEHOLDER,
  usageStrip,
  renderUsageStrip,
  bindings = [],
  selectedRouteModel = null,
  preferredSelection = false,
  preferenceReason = '',
  onModelChange,
  onSetModelDefault,
  modelOptions,
  manualRoutes,
  onManualModelChoice,
  onModelPickerFocus,
  modelPickerLoading = false,
  onOpenProviderAdmin,
  onSetUpAuto,
  pickerPrefs,
  imageOutputNotice,
  value: controlledValue,
  onValueChange,
  onFocusObservation,
}: ComposerProps) {
  const [value, setValue] = useState('');
  const draft = controlledValue ?? value;
  const updateValue = (next: string) => { if (controlledValue === undefined) setValue(next); onValueChange?.(next); };
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const inputProbe = useRef({ keySeen: false, changeSeen: false });
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const chooserCapture = useRef<ImageChooserCapture | null>(null);
  const idPrefix = useId().replace(/:/g, '');

  const hasText = draft.trim().length > 0;
  const hasReadyImage = images.some((image) => image.state === 'ready' && image.canonical !== undefined);
  const hasBlockedImage = images.some((image) => image.state !== 'ready' || image.canonical === undefined);
  const hasFailedImage = images.some((image) => image.state === 'failed' || image.state === 'aborted');
  const stopAction = inbox?.busy === true && !hasText && images.length === 0 && onStop !== undefined;
  const sendDisabled = stopAction ? noHost : noHost || (!selectedRouteModel && !inbox?.busy) || (!hasText && !hasReadyImage) || hasBlockedImage;
  const fieldState = noHost ? 'disabled' : hasText ? 'typed' : 'empty';
  const sendReason = stopAction ? undefined : noHost
    ? 'Send unavailable: no agent host is connected.'
    : !selectedRouteModel && !inbox?.busy ? 'Send unavailable: choose a provider model.'
    : hasBlockedImage
        ? hasFailedImage ? 'Remove the failed attachment to send.' : 'Send unavailable: wait for attached files to finish, or remove them.'
      : !hasText && !hasReadyImage
        ? 'Send unavailable: enter a message or attach a file.'
        : undefined;
  const sendReasonId = `${idPrefix}-send-reason`;
  const attachReasonId = `${idPrefix}-attach-reason`;
  const effortErrorId = `${idPrefix}-effort-error`;
  const accessErrorId = `${idPrefix}-access-error`;
  const attachDisabled = noHost || onAttach === undefined || onImageFiles === undefined || !imageImportAvailable;
  const imageNotes = imageInputNotes(imageInput);
  const attachLabel = attachDisabled ? 'File attachments unavailable' : imageNotes ? `Attach file (${imageNotes.attach})` : 'Attach file';
  const interruptHint = inbox?.busy === true && !stopAction;
  const interruptHintId = `${idPrefix}-interrupt-hint`;
  const sendDescribedBy = [sendReason === undefined ? '' : sendReasonId, interruptHint ? interruptHintId : ''].filter(Boolean).join(' ') || undefined;
  // The draft is also set by the host (Escape restore, edit-and-resend, tab switch), which fires no onChange.
  useLayoutEffect(() => {
    const el = textareaRef.current;
    if (el === null) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, MAX_TEXTAREA_HEIGHT_PX)}px`;
  }, [draft]);

  function observeFocus(point: ComposerFocusObservation['point'], pointerType: ComposerFocusObservation['pointer_type'], trusted: boolean): void {
    if (!trusted || onFocusObservation === undefined) return;
    const observationId = globalThis.crypto?.randomUUID?.();
    if (observationId === undefined) return;
    requestAnimationFrame(() => {
      const input = textareaRef.current;
      if (input === null) return;
      onFocusObservation({ observation_id: observationId, point, pointer_type: pointerType,
        document_has_focus: document.hasFocus(), active_element_category: document.activeElement === input ? 'composer' : 'other',
        event_trusted: true, settled: true });
    });
  }

  function commitSend(interrupt = false): void {
    const trimmed = draft.trim();
    if ((trimmed.length === 0 && !hasReadyImage) || noHost || sendDisabled) return;
    onSend(draft, interrupt);
    if (controlledValue === undefined) updateValue('');
  }

  const slash = useSlashMenu({ draft, disabled: noHost, setDraft: updateValue, run: (text) => {
    if (sendDisabled) return false;
    onSend(text, false);
    if (controlledValue === undefined) updateValue('');
    return true;
  } });

  function handleKeyDown(event: KeyboardEvent<HTMLTextAreaElement>): void {
    if (!inputProbe.current.keySeen) {
      inputProbe.current.keySeen = true;
      recordDiagnosticMetadata('composer.key.received', { focused: document.activeElement === event.currentTarget,
        category: event.key === 'Enter' ? 'enter' : event.key.length === 1 ? 'character' : 'control' });
    }
    // A key the input method is composing with accepts or cancels its text: it sends nothing and works no slash row.
    if (inputMethodOwnsKey(event, 'composer', 'chat')) return;
    if (slash.onKeyDown(event)) return;
    if (event.key === 'Escape' && inbox?.escape()) { event.preventDefault(); event.stopPropagation(); return; }
    if (event.key !== 'Enter') return;
    if (event.shiftKey) return;
    event.preventDefault();
    commitSend(event.ctrlKey || event.metaKey);
  }

  function handlePaste(event: ClipboardEvent<HTMLTextAreaElement>): void {
    recordDiagnosticMetadata('composer.paste.received', { focused: document.activeElement === event.currentTarget,
      images: clipboardImages(event.clipboardData).length, text: event.clipboardData.types.includes('text/plain') });
    const files = clipboardImages(event.clipboardData);
    attachReceipt('paste_images', { ...describeFiles(files), clipboard_types: Array.from(event.clipboardData.types).join(',').slice(0, 200), clipboard_files: event.clipboardData.files.length, attach_disabled: attachDisabled });
    if (files.length === 0) return;
    event.preventDefault();
    if (attachDisabled) {
      onImagePasteFeedback?.('Image paste is unavailable until Chat can import attachments.');
      return;
    }
    const capture = onAttach?.() ?? null;
    if (capture === null) {
      onImagePasteFeedback?.('Open a conversation before pasting an image.');
      return;
    }
    onImagePasteFeedback?.(onImageFiles?.(files, capture) ?? null);
  }

  const composerSettings = <>
          {bindings.length > 0 || modelOptions !== undefined ? <BindingChipSelect bindings={bindings} options={modelOptions} selectedRouteModel={selectedRouteModel} preferredSelection={preferredSelection} preferenceReason={preferenceReason} disabled={noHost || onModelChange === undefined} loading={modelPickerLoading} onFocus={onModelPickerFocus} onChange={onModelChange} onSetDefault={onSetModelDefault} onOpenAdmin={onOpenProviderAdmin} onSetUpAuto={onSetUpAuto} prefs={pickerPrefs} /> : <ComposerChipView name="Model" label={modelLabel} showActivity />}
          <EffortChipSelect level={effortOverride} effective={effortLevel} source={effortSource} options={effortOptions} disabled={noHost || onEffortChange === undefined || effortBusy} errorId={effortError !== null ? effortErrorId : undefined} onChange={onEffortChange} />
          <AccessChip permission={accessTier} defaultTier={accessDefaultTier} disabled={noHost || accessBusy || onAccessTierChange === undefined}
            error={accessError} errorId={accessErrorId} onChange={onAccessTierChange} />
          {imageOutputNotice && <ImageOutputChip notice={imageOutputNotice} onOpenAdmin={onOpenProviderAdmin} />}
  </>;

  return (
    <div className="gormlinComposer">
      <div className="gormlinComposer__inner">
        <SlashMenu menu={slash} />
        <div className="gormlinComposer__field" data-state={fieldState}>
          <textarea
            ref={textareaRef}
            className="gormlinComposer__textarea gormlin-focus-ring"
            data-conversation-input=""
            data-context-menu-editable=""
            data-context-menu-composer=""
            aria-label="Message"
            {...(slash.open ? { role: 'combobox', 'aria-expanded': true, 'aria-haspopup': 'listbox', 'aria-autocomplete': 'list', 'aria-controls': slash.listId, 'aria-activedescendant': slash.optionId(slash.active) } as const : {})}
            aria-describedby={sendDescribedBy}
            placeholder={noHost ? 'No agent host connected.' : placeholder}
            value={draft}
            disabled={noHost}
            rows={1}
            onFocus={(event) => { inputProbe.current = { keySeen: false, changeSeen: false }; recordDiagnosticMetadata('composer.focus', { active: document.activeElement === textareaRef.current }); observeFocus('focus-settled', 'none', event.isTrusted); }}
            onPointerDown={(event) => { const type = event.pointerType.slice(0, 64) || 'none'; observeFocus('pointerdown-settled', type, event.isTrusted); }}
            onPointerUp={(event) => { const type = event.pointerType.slice(0, 64) || 'none'; observeFocus('pointerup-settled', type, event.isTrusted); }}
            onBlur={() => recordDiagnosticMetadata('composer.blur', { key_seen: inputProbe.current.keySeen, change_seen: inputProbe.current.changeSeen })}
            onChange={(event) => {
              if (!inputProbe.current.changeSeen) { inputProbe.current.changeSeen = true; recordDiagnosticMetadata('composer.change.received', { focused: document.activeElement === event.currentTarget }); }
              updateValue(event.target.value);
            }}
            onKeyDown={handleKeyDown}
            onPaste={handlePaste}
          />
          <button
            type="button"
            className="gormlinComposer__iconButton gormlinComposer__attach target-size"
            aria-label={attachLabel}
            title={attachLabel}
            data-image-input={imageInput?.support}
            aria-describedby={attachDisabled ? attachReasonId : undefined}
            disabled={attachDisabled}
            onClick={() => { const capture = onAttach?.() ?? null; chooserCapture.current = capture; attachReceipt('picker_click', { capture: capture !== null }); if (capture !== null) fileInputRef.current?.click(); }}
          >
            <svg width="16" height="16" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
              <path d="M12.8 8.2 8.3 12.7a2.6 2.6 0 1 1-3.7-3.7l5-5a1.8 1.8 0 1 1 2.6 2.6l-5 5a1 1 0 1 1-1.4-1.4l4.3-4.3" />
            </svg>
          </button>
          <input ref={fileInputRef} type="file" multiple hidden onChange={(event) => {
            attachReceipt('picker_change', { delivered: event.target.files?.length ?? 0, capture: chooserCapture.current !== null });
            if (event.target.files !== null && event.target.files.length > 0) onImagePasteFeedback?.(onImageFiles?.(Array.from(event.target.files), chooserCapture.current) ?? null);
            chooserCapture.current = null; event.target.value = '';
          }} />
          {besideSend}
          <ComposerQueueJump visible={interruptHint} canSendNow={!sendDisabled} onSendNow={() => commitSend(true)} onStop={onStop} />
          <button
            type="button"
            className="gormlinComposer__iconButton gormlinComposer__send target-size"
            aria-label={stopAction ? 'Stop current chat' : inbox?.busy ? 'Send message to the running agent' : 'Send message'}
            title={stopAction ? 'Stop' : sendDisabled && sendReason !== undefined ? sendReason : interruptHint ? `Send: ${INTERRUPT_HINT}` : 'Send'}
            aria-describedby={sendDescribedBy}
            disabled={sendDisabled}
            onClick={() => stopAction ? onStop?.() : commitSend()}
          >
            <svg width="15" height="15" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
              {stopAction ? <rect x="4" y="4" width="10" height="10" rx="1" fill="currentColor" stroke="none" />
                : <path d={inbox?.busy ? 'M4 9h10M9 4v10' : 'M3 9h11M9.6 4.4 14.2 9l-4.6 4.6'} />}
            </svg>
          </button>
        </div>

        {fieldNote}
        <ComposerImageChips images={images} onRemove={onRemoveImage ?? (() => undefined)} />
        {hasBlockedImage && hasFailedImage && !stopAction ? <p className="gormlinComposer__imageNote" id={sendReasonId} role="status">{sendReason}</p> : null}
        {imageNotes && images.some((image) => image.canonical?.type !== 'document') ? (
          <p className="gormlinComposer__imageNote" role="status" data-image-input={imageInput?.support}>{imageNotes.attached}</p>
        ) : null}

        {renderUsageStrip ? <div className="gormlinComposer__usageSlot">{renderUsageStrip(composerSettings)}</div> : <>
          <div className="gormlinComposer__chipRow" role="group" aria-label="Composer settings">{composerSettings}</div>
          {usageStrip !== undefined && <div className="gormlinComposer__usageSlot">{usageStrip}</div>}
        </>}
      </div>

      {sendReason !== undefined && !(hasBlockedImage && hasFailedImage && !stopAction) ? (
        <span id={sendReasonId} className="gormlin-visually-hidden">
          {sendReason}
        </span>
      ) : null}
      {interruptHint ? <span id={interruptHintId} className="gormlin-visually-hidden">{INTERRUPT_HINT}</span> : null}
      {attachDisabled ? (
        <span id={attachReasonId} className="gormlin-visually-hidden">
          Attachments are unavailable in this host state.
        </span>
      ) : null}
      {effortError !== null ? (
        <span id={effortErrorId} className="gormlin-visually-hidden">
          {effortError}
        </span>
      ) : null}
    </div>
  );
}

export default Composer;
