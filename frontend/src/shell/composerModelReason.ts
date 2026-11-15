import { modelNoteText } from '../bridge/modelInventoryText';

const notChatReasons = new Set(['ollama: chat_completion_unsupported']);

/** Route failures retain their actual cause; model inventory has separate advisory copy. */
export function composerModelReason(reason: string | undefined): string | undefined {
  return reason === undefined ? undefined : modelNoteText(reason) ?? reason;
}

/** What a picker row says for a note code that has no plain words in
 * modelNoteText. Admin › Providers shows the code beside the model, and the
 * ui.events picker record (composer.model_picker_route) names it. */
export const UNMAPPED_MODEL_NOTE = 'Model note · see Admin › Providers';

/** The note itself when it is a bare diagnostic code ("vendor: snake_code", a
 * snake_code or an ERR- code) with no plain words, else undefined. */
export function unmappedModelNoteCode(note: string | undefined): string | undefined {
  const trimmed = note?.trim();
  if (!trimmed || modelNoteText(trimmed) !== undefined) return undefined;
  return /^ERR-[A-Z0-9-]+$/.test(trimmed) || /^(?:[a-z][a-z0-9.-]*:\s*)?[a-z0-9]+(?:_[a-z0-9]+)+$/i.test(trimmed)
    ? trimmed : undefined;
}

/** A picker row never shows a raw diagnostic code. A known code reads as its
 * plain words, an unknown one as a pointer to Admin, and a note written as a
 * sentence is shown as written. A note is advice: the row stays choosable. */
export function composerModelNote(note: string | undefined): string | undefined {
  if (!note) return undefined;
  const known = modelNoteText(note);
  if (known) return known;
  return unmappedModelNoteCode(note) ? UNMAPPED_MODEL_NOTE : note;
}

/** Models whose provider listing says they cannot chat (Ollama embedders; OpenAI embedding,
 * speech, transcription, image, video, moderation, realtime, audio and
 * legacy-completions families) are not chat choices. Gemini name-family
 * classifications are advisory because its inventory lists generateContent
 * support; the provider decides whether a selected model accepts the request. */
export function isChatCapableModel(model: { readonly unavailable_reason?: string }): boolean {
  const reason = model.unavailable_reason;
  if (reason === undefined) return true;
  return !notChatReasons.has(reason) && !reason.startsWith('openai: chat_unsupported_');
}
