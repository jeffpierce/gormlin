export interface HostClosingLatch { current: boolean }

export function noteArtifactReadSucceeded(hostClosing: HostClosingLatch): void {
  hostClosing.current = false;
}

export function noteArtifactReadFailed(hostClosing: HostClosingLatch, hostShutdown: boolean): void {
  if (hostShutdown) hostClosing.current = true;
}
