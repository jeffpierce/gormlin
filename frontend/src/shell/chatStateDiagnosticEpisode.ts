export interface ChatStateDiagnosticEpisode { cause: string; readonly since: number; warned: boolean }

export interface ChatStateEpisodeUpdate {
  readonly active: boolean;
  readonly warningCause?: string;
  readonly recoveredCause?: string;
}

/** A cause change updates the receipt, while only an empty cause ends the episode. */
export function reconcileChatStateEpisode(episode: ChatStateDiagnosticEpisode, cause: string, now: number,
  persistenceWindowMs: number): ChatStateEpisodeUpdate {
  if (!cause) return { active: false, ...(episode.warned ? { recoveredCause: episode.cause } : {}) };
  episode.cause = cause;
  if (!episode.warned && now - episode.since >= persistenceWindowMs) {
    episode.warned = true;
    return { active: true, warningCause: cause };
  }
  return { active: true };
}
