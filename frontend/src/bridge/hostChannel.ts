/** A page-side channel that carries serialized bridge messages. */
export interface HostChannel {
  postMessage(message: string): void;
  addEventListener(
    type: 'message',
    listener: (event: { data: unknown }) => void,
  ): void;
}

/** A local refusal that tells callers whether any bytes could have been sent. */
export class HostChannelPostError extends Error {
  readonly delivery: 'unsent' | 'uncertain';
  readonly cause: string;

  constructor(delivery: 'unsent' | 'uncertain', cause: string) {
    super(cause);
    this.name = 'HostChannelPostError';
    this.delivery = delivery;
    this.cause = cause;
  }
}
