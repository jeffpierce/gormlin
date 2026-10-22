import { modelNoteText } from '../bridge/modelInventoryText';

const notChatReasons = new Set(['ollama: chat_completion_unsupported', 'gemini: speech_output_model',
  'gemini: music_output_model', 'gemini: interactions_api_only', 'gemini: transcription_model', 'gemini: live_audio_model',
  'gemini: image_output_model', 'gemini: computer_use_model', 'gemini: not_chat_model']);

/** Route failures retain their actual cause; model inventory has separate advisory copy. */
export function composerModelReason(reason: string | undefined): string | undefined {
  return reason === undefined ? undefined : modelNoteText(reason) ?? reason;
}

export function composerModelNote(note: string | undefined): string | undefined {
  if (!note) return undefined;
  const known = modelNoteText(note);
  if (known) return known;
  // An unmapped diagnostic code is shown with the code itself rather than
  // hidden. Its source may be the provider or one of Gormlin's own route checks
  // (an ERR- code, a relay probe), so the wording names no source.
  const code = /\bERR-[A-Z0-9-]+\b/.exec(note)?.[0]
    ?? (/^(?:[a-z][a-z0-9.-]*:\s*)?[a-z0-9]+(?:_[a-z0-9]+)+$/i.test(note.trim()) ? note.trim() : undefined);
  if (code) return `Marked unavailable on this route (${code})`;
  return note;
}

/** Models whose provider listing says they cannot chat (Ollama embedders; Gemini
 * speech, music, transcription, image and live-audio generators; OpenAI embedding,
 * speech, transcription, image, video, moderation, realtime, audio and
 * legacy-completions families) are not chat choices. Admin still lists them with
 * the reason, and the onboarding picker already excludes them. */
export function isChatCapableModel(model: { readonly unavailable_reason?: string }): boolean {
  const reason = model.unavailable_reason;
  if (reason === undefined) return true;
  return !notChatReasons.has(reason) && !reason.startsWith('openai: chat_unsupported_');
}
