import type { ShellToolCall } from './transcriptModel';
import { describeToolAction, describeToolFailure, describeToolResult } from './toolResultFacts';
import { isHostCancelledTool } from './toolCancellationFacts';
import { withoutUntrustedFrames } from './untrustedFrameText';

type LiveCall = Extract<ShellToolCall, { kind: 'live-tool-call' }>;

// Summaries read the content inside host security frames; Technical details
// keep the frames exactly as the model received them.
function observedText(call: LiveCall): string {
  if (call.result?.trim()) return withoutUntrustedFrames(call.result);
  return withoutUntrustedFrames((call.blocks ?? []).flatMap((block) => {
    if (block.kind === 'text' || block.kind === 'json') return [block.text];
    if (block.kind === 'audio' || block.kind === 'document' || block.kind === 'resource') return [block.text ?? ''];
    if (block.kind === 'resource_link') return [block.text];
    return [];
  }).filter((text) => text.trim() !== '').join('\n'));
}

function resultBodySummary(call: LiveCall): string {
  const labels = [...new Set((call.blocks ?? []).map((block) => block.kind === 'json' ? 'structured data'
    : block.kind === 'resource_link' ? 'link' : block.kind === 'opaque' ? 'unsupported content' : block.kind))];
  if (labels.length > 0) return `result includes ${labels.join(', ')}`;
  if (call.structuredContent !== undefined) return 'structured result data is available';
  if (call.originalResult !== undefined) return 'complete original result is available';
  return '';
}

function observedStatus(call: LiveCall): LiveCall['status'] {
  if (call.status !== 'unknown') return call.status;
  if (!call.result?.trim() && !call.errorMessage?.trim() && (call.blocks?.length ?? 0) === 0
    && call.structuredContent === undefined && call.originalResult === undefined) return 'unknown';
  const metadata = typeof call.resultMetadata === 'object' && call.resultMetadata !== null
    ? call.resultMetadata as Record<string, unknown> : null;
  return call.errorMessage?.trim() || metadata?.is_error === true ? 'error' : 'done';
}

/** Keep the summary grounded in the call and its observed result. Full source
 * arguments, IDs, and provider payload remain available in Technical details. */
export function toolResultPresentation(call: LiveCall): { summary: string; stillRunning: boolean; stateWord?: 'Stopped'; observedStatus: LiveCall['status'] } {
  const browserData = call.name === 'browser' ? call.blocks?.find((block) => block.kind === 'json') : undefined;
  const summaryResult = browserData?.kind === 'json' ? browserData.text : observedText(call);
  const action = describeToolAction(call.name, call.arguments, summaryResult);
  const status = observedStatus(call);
  // Provider retry status cards carry their own plain text (http retry).
  if (call.statusCard) {
    if (call.status === 'running') return { summary: call.note || `${action} · running`, stillRunning: false, observedStatus: call.status };
    if (call.result) return { summary: call.result, stillRunning: false, observedStatus: status };
    if (call.note) return { summary: call.note, stillRunning: false, observedStatus: status };
  }
  if (isHostCancelledTool(call)) return { summary: action, stillRunning: false, stateWord: 'Stopped', observedStatus: call.status };
  if (status === 'running') return { summary: `${action} · running`, stillRunning: false, observedStatus: status };
  if (status === 'unknown') return { summary: `${action} · result not observed`, stillRunning: false, observedStatus: status };
  if (status === 'error') {
    const meta = typeof call.resultMetadata === 'object' && call.resultMetadata !== null ? call.resultMetadata as Record<string, unknown> : null;
    // MCP failures keep their canonical body in errorMessage (result is
    // intentionally absent for the result-or-error wire shape). Feed that
    // observed body to the same bounded summary projection so the collapsed
    // row does not claim details are missing when they are present below.
    const failureText = call.errorMessage ?? call.result;
    const failure = failureText === undefined ? undefined : withoutUntrustedFrames(failureText);
    const remote = call.name === 'mcp' && meta?.is_error === true ? describeToolResult(call.name, call.arguments, failure, call.resultMetadata).text : '';
    const body = resultBodySummary(call);
    return { summary: `${action} · failed: ${remote || describeToolFailure(failure)}${body ? ` · ${body}` : ''}`, stillRunning: false, observedStatus: status };
  }
  // Browser blocks preserve machine-readable Data separately from the model's
  // untrusted-content frame. Project those facts for the human summary while
  // retaining the exact source/security frame in technical details.
  const result = describeToolResult(call.name, call.arguments, summaryResult || undefined, call.resultMetadata);
  const body = resultBodySummary(call);
  const nonTextBlocks = (call.blocks ?? []).some((block) => !['text', 'json'].includes(block.kind));
  const generic = result.text === 'result details were not returned'
    || result.text === 'a result was returned, but its details are not available here';
  const details = body && (!summaryResult.trim() || generic || nonTextBlocks) ? body : result.text;
  return { summary: `${action} · ${details}`, stillRunning: result.running, observedStatus: status };
}
