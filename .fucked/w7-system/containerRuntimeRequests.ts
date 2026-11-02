import { CONTAINER_RUNTIME, parseContainerRuntime, type ContainerRuntimeClient } from './securityContainerWire';
import type { ClientRequest } from './clientRequests';

export function containerRuntimeRequests(request: ClientRequest): ContainerRuntimeClient {
  return {
    containerRuntime: () => request('query', CONTAINER_RUNTIME.read, {}, [CONTAINER_RUNTIME.read], 15_000).then(parseContainerRuntime),
    // Detection shells out to the runtime CLI; the host bounds each probe at 30s.
    refreshContainerRuntime: () => request('command', CONTAINER_RUNTIME.refresh, {}, [CONTAINER_RUNTIME.refresh], 45_000).then(parseContainerRuntime),
  };
}
