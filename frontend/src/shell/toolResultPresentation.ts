import type { ShellToolCall } from './transcriptModel';
import { unfoldToolView } from './foldedToolView';
import { failedToolAction, failureWord } from './toolFailureVerb';
import { describeToolAction, describeToolFailure, describeToolResult } from './toolResultFacts';
import { isHostCancelledTool } from './toolCancellationFacts';
import { withoutUntrustedFrames } from './untrustedFrameText';
import { browserBatchSummary } from './browserToolResultFacts';
import { webmcpCallSummary } from './webmcpToolResultFacts';
import { FOREGROUND_JOB_TOOLS, movedJobOf } from './backgroundCallsModel';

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

function hostMetadata(call: LiveCall): Record<string, unknown> | null {
  return typeof call.resultMetadata === 'object' && call.resultMetadata !== null
    ? call.resultMetadata as Record<string, unknown> : null;
}

function isRemoteMcpCall(call: LiveCall): boolean {
  return call.name === 'mcp' && hostMetadata(call)?.source === 'mcp';
}

function remoteMcpContent(call: LiveCall): string {
  const allBlocks = call.blocks ?? [];
  const count = hostMetadata(call)?.content_block_count;
  const blocks = typeof count === 'number' && Number.isInteger(count) && count >= 0
    ? allBlocks.slice(0, count)
    : allBlocks.filter((block) => {
      if (block.kind !== 'text' && block.kind !== 'json') return true;
      const content = withoutUntrustedFrames(block.text).trim();
      return !content.startsWith('Remote metadata (JSON):') && !content.startsWith('Structured content (JSON):');
    });
  const text = withoutUntrustedFrames(blocks.flatMap((block) => {
    if (block.kind === 'text' || block.kind === 'json') return [block.text];
    if (block.kind === 'audio' || block.kind === 'document' || block.kind === 'resource') return [block.text ?? ''];
    if (block.kind === 'resource_link') return [block.text];
    return [];
  }).filter((value) => value.trim() !== '').join('\n')).replace(/\s+/g, ' ').trim();
  if (text !== '') return text.length <= 100 ? text : `${text.slice(0, 99)}…`;
  if (blocks.length === 0 && typeof count === 'number' && count > 0) return 'Remote content was not available here';
  if (blocks.length === 0) return 'No content returned';
  const labels = [...new Set(blocks.map((block) => block.kind === 'json' ? 'structured data'
    : block.kind === 'resource_link' ? 'link' : block.kind === 'opaque' ? 'unsupported content' : block.kind))];
  return `Content returned: ${labels.join(', ')}`;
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
  if (call.status !== 'unobserved') return call.status;
  if (!call.result?.trim() && !call.errorMessage?.trim() && (call.blocks?.length ?? 0) === 0
    && call.structuredContent === undefined && call.originalResult === undefined) return 'unobserved';
  const metadata = typeof call.resultMetadata === 'object' && call.resultMetadata !== null
    ? call.resultMetadata as Record<string, unknown> : null;
  return call.errorMessage?.trim() || metadata?.is_error === true ? 'error' : 'done';
}

/** Keep the summary grounded in the call and its observed result. Full source
 * arguments, IDs, and provider payload remain available in Technical details. */
export function toolResultPresentation(call: LiveCall): { summary: string; stillRunning: boolean; hostQualified?: boolean; stateWord?: 'Stopped' | 'denied' | 'moved to the background'; movedToBackground?: boolean; observedStatus: LiveCall['status'] } {
  const browserData = call.name === 'browser' ? call.blocks?.find((block) => block.kind === 'json') : undefined;
  const remoteMcp = isRemoteMcpCall(call);
  const summaryResult = browserData?.kind === 'json' ? browserData.text : remoteMcp ? '' : observedText(call);
  const status = observedStatus(call);
  const actionResult = status === 'error' ? call.errorMessage ?? summaryResult : summaryResult;
  const action = describeToolAction(call.name, call.arguments, actionResult, status);
  // Provider retry status cards carry their own plain text (http retry).
  if (call.statusCard) {
    if (call.status === 'running') return { summary: call.note || `${action} · running`, stillRunning: false, observedStatus: call.status };
    if (call.result) return { summary: call.result, stillRunning: false, observedStatus: status };
    if (call.note) return { summary: call.note, stillRunning: false, observedStatus: status };
  }
  const webmcp = webmcpCallSummary(call);
  if (webmcp !== null) return { summary: webmcp, stillRunning: false, hostQualified: true, observedStatus: status };
  if (isHostCancelledTool(call)) return { summary: action, stillRunning: false, stateWord: 'Stopped', observedStatus: call.status };
  if (status === 'running') return { summary: `${action} · running`, stillRunning: false, observedStatus: status };
  if (status === 'unobserved') return { summary: `${action} · result not observed`, stillRunning: false, observedStatus: status };
  const batch = browserData?.kind === 'json' ? browserBatchSummary(browserData.text) : null;
  if (batch !== null) return { summary: batch, stillRunning: false, observedStatus: status };
  // The call returned because its command was moved to the background; the job keeps running and reports back later.
  if (status === 'done' && FOREGROUND_JOB_TOOLS.has(call.name) && movedJobOf(call.result) !== null) return { summary: `${action} · moved to the background`, stillRunning: false, stateWord: 'moved to the background', movedToBackground: true, observedStatus: status };
  if (status === 'error') {
    const meta = typeof call.resultMetadata === 'object' && call.resultMetadata !== null ? call.resultMetadata as Record<string, unknown> : null;
    // MCP failures keep their canonical body in errorMessage (result is
    // intentionally absent for the result-or-error wire shape). Feed that
    // observed body to the same bounded summary projection so the collapsed
    // row does not claim details are missing when they are present below.
    const failureText = call.errorMessage ?? call.result;
    const failure = failureText === undefined ? undefined : withoutUntrustedFrames(failureText);
    if (failure?.includes('ERR-TOOL-TIER-DENIED')) return { summary: `${action} · ${describeToolFailure(failure)}`, stillRunning: false, stateWord: 'denied', observedStatus: status };
    const remoteContent = remoteMcp ? remoteMcpContent(call) : '';
    const remote = call.name === 'mcp' && meta?.is_error === true
      ? remoteMcp ? `Remote tool reported an error${remoteContent === 'No content returned' ? '' : `: ${remoteContent}`}`
        : describeToolResult(call.name, call.arguments, failure, call.resultMetadata).text : '';
    const body = resultBodySummary(call);
    if (call.name === 'fs' && action.startsWith('Write failed')) return { summary: `${action} · ${describeToolFailure(failure)}`, stillRunning: false, observedStatus: status };
    return { summary: `${failedToolAction(unfoldToolView(call.name, call.arguments).name, action)} · ${failureWord(failure)}: ${remote || describeToolFailure(failure)}${body ? ` · ${body}` : ''}`, stillRunning: false, observedStatus: status };
  }
  if (call.name === 'fs' && action.startsWith('Wrote ')) return { summary: action, stillRunning: false, observedStatus: status };
  // Browser blocks preserve machine-readable Data separately from the model's
  // untrusted-content frame. Project those facts for the human summary while
  // retaining the exact source/security frame in technical details.
  const result = describeToolResult(call.name, call.arguments, summaryResult || undefined, call.resultMetadata);
  const body = resultBodySummary(call);
  const nonTextBlocks = (call.blocks ?? []).some((block) => !['text', 'json'].includes(block.kind));
  const generic = result.text === 'result details were not returned'
    || result.text === 'a result was returned, but its details are not available here';
  const details = remoteMcp ? remoteMcpContent(call) : body && (!summaryResult.trim() || generic || nonTextBlocks) ? body : result.text;
  return { summary: `${action} · ${details}`, stillRunning: result.running, observedStatus: status };
}
