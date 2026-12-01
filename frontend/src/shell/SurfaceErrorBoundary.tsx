import { Component, Fragment, createRef, type ErrorInfo, type ReactNode } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import './surface-error.css';
import { ANNOUNCER_ASSERTIVE_ID } from './Announcer';
import { reportSurfaceFailure, surfaceFailureDiagnostic } from './surfaceFailureDiagnostic';

export type SurfaceName = 'board' | 'jobs' | 'teams' | 'browser' | 'artifacts' | 'admin' | 'chat' | 'help' | 'document';
type FailureClass = 'render failure' | 'explicit diagnostic';
type CopyState = 'idle' | 'copied' | 'failed' | 'unavailable';

let fallbackTraceSequence = 0;

interface SurfaceErrorState {
  readonly failureClass: FailureClass | null;
  readonly traceId: string | null;
  readonly capturedAt: string | null;
  readonly copyState: CopyState;
  readonly diagnostic?: ReturnType<typeof surfaceFailureDiagnostic>;
  readonly reportState?: 'pending' | 'recorded' | 'failed';
  readonly probeGenerationSeen: number | undefined;
  readonly reloadKey: number;
}

export interface SurfaceErrorBoundaryProps {
  readonly surface: SurfaceName;
  readonly children: ReactNode;
  /** Incrementing this value arms the explicitly local render diagnostic. */
  readonly probeGeneration?: number;
}

function surfaceLabel(surface: SurfaceName): string {
  return surface[0].toUpperCase() + surface.slice(1);
}

/** A surface crash changes what the operator should do next, so it interrupts through the assertive region. */
function announceAssertive(text: string): void {
  const region = typeof document === 'undefined' ? null : document.getElementById(ANNOUNCER_ASSERTIVE_ID);
  if (region === null) return;
  region.textContent = '';
  requestAnimationFrame(() => { region.textContent = text; });
}

function localTraceId(): string {
  if (typeof globalThis.crypto?.randomUUID === 'function') return globalThis.crypto.randomUUID();
  fallbackTraceSequence += 1;
  return `local-trace-${Date.now().toString(36)}-${fallbackTraceSequence}`;
}

function traceText(surface: SurfaceName, state: SurfaceErrorState): string {
  return [
    'gormlin.surface-error.v1',
    `surface=${surface}`,
    `failure_class=${state.failureClass ?? 'render failure'}`,
    `trace_id=${state.traceId ?? 'local-trace-id-unavailable'}`,
    `captured_at=${state.capturedAt ?? 'time-unavailable'}`,
    'event=shell.surface_render_failed',
    `host_record=${state.reportState ?? 'pending'}`,
    `cause=${state.diagnostic?.cause ?? 'not classified'}`,
    `source=${state.diagnostic?.source ?? 'not available'}`,
    `cause_fingerprint=${state.diagnostic?.fingerprint ?? 'not available'}`,
    'details=raw message and component data omitted to avoid copying conversation or page content',
  ].join('\n');
}

function ProbeChild({ generation, seen, reloadKey, children }: {
  readonly generation: number | undefined; readonly seen: number | undefined;
  readonly reloadKey: number; readonly children: ReactNode;
}) {
  if (generation !== undefined && generation !== seen) throw new Error('surface render diagnostic');
  return <Fragment key={reloadKey}>{children}</Fragment>;
}

export class SurfaceErrorBoundary extends Component<SurfaceErrorBoundaryProps, SurfaceErrorState> {
  private readonly headingRef = createRef<HTMLHeadingElement>();
  private readonly surfaceRef = createRef<HTMLElement>();
  private mounted = false;

  public constructor(props: SurfaceErrorBoundaryProps) {
    super(props);
    this.state = { failureClass: null, traceId: null, capturedAt: null, copyState: 'idle', probeGenerationSeen: props.probeGeneration, reloadKey: 0 };
  }

  public static getDerivedStateFromError(): Partial<SurfaceErrorState> {
    return { failureClass: 'render failure', traceId: localTraceId(), capturedAt: new Date().toISOString(), copyState: 'idle', reportState: 'pending', diagnostic: undefined };
  }

  public componentDidMount(): void {
    this.mounted = true;
    if (this.state.failureClass !== null) this.headingRef.current?.focus({ preventScroll: true });
  }

  public componentWillUnmount(): void { this.mounted = false; }

  public componentDidCatch(error: unknown, info: ErrorInfo): void {
    const diagnostic = surfaceFailureDiagnostic(error, info);
    const traceId = this.state.traceId!;
    announceAssertive(`The ${surfaceLabel(this.props.surface)} surface stopped rendering.`);
    this.setState((state) => ({ diagnostic, failureClass: this.props.probeGeneration !== state.probeGenerationSeen ? 'explicit diagnostic' : state.failureClass }));
    void reportSurfaceFailure(this.props.surface, traceId, this.state.capturedAt!, diagnostic).then(
      () => { if (this.mounted && this.state.traceId === traceId) this.setState({ reportState: 'recorded' }); },
      () => { if (this.mounted && this.state.traceId === traceId) this.setState({ reportState: 'failed' }); },
    );
  }

  public componentDidUpdate(_previousProps: SurfaceErrorBoundaryProps, previousState: SurfaceErrorState): void {
    if (this.state.failureClass !== null && previousState.failureClass === null) this.headingRef.current?.focus({ preventScroll: true });
    if (this.state.failureClass === null && previousState.failureClass !== null) this.surfaceRef.current?.focus({ preventScroll: true });
  }

  private reload = (): void => {
    this.setState((state) => ({ failureClass: null, traceId: null, capturedAt: null, copyState: 'idle', diagnostic: undefined, reportState: undefined, probeGenerationSeen: this.props.probeGeneration, reloadKey: state.reloadKey + 1 }));
  };

  private copyTrace = (): void => {
    const traceId = this.state.traceId;
    const text = traceText(this.props.surface, this.state);
    if (typeof navigator === 'undefined' || navigator.clipboard === undefined) {
      this.setState({ copyState: 'unavailable' }); return;
    }
    navigator.clipboard.writeText(text).then(
      () => {
        if (this.mounted && this.state.failureClass !== null && this.state.traceId === traceId) this.setState({ copyState: 'copied' });
      },
      () => {
        if (this.mounted && this.state.failureClass !== null && this.state.traceId === traceId) this.setState({ copyState: 'failed' });
      },
    );
  };

  public render(): ReactNode {
    const label = surfaceLabel(this.props.surface);
    const headingId = `surface-error-heading-${this.state.traceId ?? this.props.surface}`;
    if (this.state.failureClass !== null) return <section className="surfaceErrorBoundary__fallback" aria-labelledby={headingId}>
      <div className="surfaceErrorBoundary__title"><StatusIndicator state={stateFor('failed')} /><h2 id={headingId} ref={this.headingRef} tabIndex={-1}>The {label} surface stopped rendering</h2></div>
      <p>Each surface is mounted in its own boundary, so the others were not torn down with this one. Whether the run itself is still going is not something this boundary can see — the Board reads it from the host.</p>
      <p className="surfaceErrorBoundary__details">Trace <code>{this.state.traceId ?? 'not observed'}</code> · {this.state.reportState === 'recorded' ? 'recorded' : this.state.reportState === 'failed' ? 'not recorded' : 'recording'}</p>
      <pre className="surfaceErrorBoundary__frame"><code>{this.state.diagnostic?.cause ?? 'cause not classified'}<br />{this.state.diagnostic?.source ?? 'code location not available'}</code></pre>
      <div className="surfaceErrorBoundary__actions"><button type="button" onClick={this.reload}>Reload this surface</button><button type="button" onClick={this.copyTrace}>Copy the trace</button></div>
      <p className="surfaceErrorBoundary__status" role="status">{this.state.copyState === 'copied' ? 'Trace copied.' : this.state.copyState === 'failed' ? 'Trace could not be copied.' : this.state.copyState === 'unavailable' ? 'Trace copy is unavailable in this host.' : ''}</p>
    </section>;
    return <section ref={this.surfaceRef} className="surfaceErrorBoundary" tabIndex={-1} aria-label={`${label} surface`}>
      <ProbeChild generation={this.props.probeGeneration} seen={this.state.probeGenerationSeen} reloadKey={this.state.reloadKey}>{this.props.children}</ProbeChild>
    </section>;
  }
}

export default SurfaceErrorBoundary;
