import { withoutUntrustedFrames } from './untrustedFrameText';

type Row = Record<string, unknown>;

function text(result: Row | null, key: string): string {
  const value = result?.[key];
  return typeof value === 'string' ? value.replace(/\s+/g, ' ').trim() : '';
}
function short(value: string, limit = 65): string { return value.length > limit ? `${value.slice(0, limit - 1)}…` : value; }
function count(value: unknown): number | null { return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null; }
const withheldReadbackLabels: Readonly<Record<string, string>> = {
  password: 'password field', hidden: 'hidden field', file: 'file field',
  autocomplete: 'sensitive autocomplete field', masked: 'masked field', unreadable: 'field classification unavailable',
};

/** The host retains JSON Data independently of its model-visible security
 * frame. Older transcript paths can expose either representation. Unwrap only
 * bounded result containers, never interpret the returned page as instructions. */
export function browserResultRow(value: unknown, depth = 0): Row | null {
  if (depth > 5) return null;
  if (typeof value === 'string') {
    if (value.length > 128_000) return null;
    const raw = withoutUntrustedFrames(value);
    try { return browserResultRow(JSON.parse(raw), depth + 1); } catch { return null; }
  }
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return null;
  const result = value as Row;
  if (text(result, 'action') !== '') return result;
  for (const key of ['web_content', 'result', 'data', 'content']) {
    const nested = browserResultRow(result[key], depth + 1);
    if (nested !== null) return nested;
  }
  return result;
}

export function browserResultAction(rawArguments: unknown, rawResult?: unknown): string {
  return text(browserResultRow(rawArguments), 'action') || text(browserResultRow(rawResult), 'action');
}

function pageName(result: Row | null): string {
  const title = text(result, 'title');
  if (title) return `“${short(title)}”`;
  const url = text(result, 'url') || text(result, 'requested_url');
  if (!url) return '';
  try {
    const parsed = new URL(url);
    return short(parsed.protocol === 'file:' ? decodeURIComponent(parsed.pathname.split('/').pop() || url) : `${parsed.host}${parsed.pathname === '/' ? '' : parsed.pathname}`);
  } catch { return short(url); }
}

export function describeBrowserAction(rawArguments: unknown, rawResult?: unknown): string {
  const action = browserResultAction(rawArguments, rawResult);
  const verbs: Record<string, string> = {
    read_page: 'Read page', screenshot: 'Captured browser screenshot', navigate: 'Navigated browser',
    back: 'Went back', forward: 'Went forward', reload: 'Reloaded page', new_tab: 'Opened browser tab',
    click_selector: 'Clicked page element', type_into_selector: 'Entered text', scroll: 'Scrolled page',
    read_accessibility_tree: 'Read accessibility tree', audit_accessibility: 'Checked page accessibility', measure_contrast: 'Measured contrast',
    list_tabs: 'Browser tabs', batch: 'Browser steps',
  };
  return verbs[action] || 'Browser action';
}

/** The whole row for a batch: how far it got, from the host's own counts.
 * Null when the batch was refused before any step, or for another action. */
export function browserBatchSummary(rawResult: unknown): string | null {
  const result = browserResultRow(rawResult);
  if (text(result, 'action') !== 'batch') return null;
  const requested = count(result?.steps_requested); const done = count(result?.steps_done);
  if (requested === null || done === null) return null;
  const steps = Array.isArray(result?.steps) ? result.steps as readonly Row[] : [];
  const stoppedAt = count(result?.stopped_at); const stopped = stoppedAt === null ? undefined : steps[stoppedAt];
  const facts = [`Did ${done} of ${requested} ${requested === 1 ? 'step' : 'steps'} on the page`];
  if (stopped !== undefined) facts.push(`step ${stoppedAt! + 1} (${text(stopped, 'action').replace(/_/g, ' ')}) ${text(stopped, 'cause') === 'ERR-BROWSER-PAGE-REPLACED' ? 'not done, a new page loaded' : text(stopped, 'status') === 'refused' ? 'refused' : 'failed'}`);
  if (steps.some((step) => text(step, 'effect') === 'unknown')) facts.push('one step may have acted without confirmation');
  return facts.join(' · ');
}

/** Project the actual observed result into the existing compact tool row.
 * Native issuance remains separate from an observed document/page effect. */
export function describeBrowserResult(action: string, result: Row | null): string {
  if (result === null) return 'Saved browser result could not be displayed';
  action = action || text(result, 'action');
  if (action === 'read_page') {
    const name = pageName(result);
    const content = [result.readable_text, result.content, result.text].find((value): value is string => typeof value === 'string' && value.trim() !== '');
    const elements = Array.isArray(result.content) ? result.content.length : null;
    const facts = [name, elements === null ? '' : `${elements} elements`, content ? `${Array.from(content).length.toLocaleString()} characters read` : elements === null ? 'no readable text returned' : '', result.truncated === true ? 'output truncated' : ''].filter(Boolean);
    return facts.join(' · ');
  }
  if (action === 'list_tabs' && Array.isArray(result.tabs)) {
    // Tab titles and URLs come from pages, so the row reports only counts.
    const tabs = result.tabs.length;
    return `Listed ${tabs} ${tabs === 1 ? 'tab' : 'tabs'}`;
  }
  if (action === 'screenshot') {
    const width = count(result.width); const height = count(result.height);
    if (width !== null && height !== null && (text(result, 'uri') || result.object !== undefined)) return `${width} × ${height} image saved`;
    return 'Screenshot result is missing its saved image details';
  }
  const outcome = text(result, 'outcome');
  if (outcome === 'effect_interrupted') return 'Command started; its page effect was not observed';
  if (outcome === 'rejected') return text(result, 'error') || 'Browser request was rejected';
  if ((action === 'switch_tab' || action === 'close_tab') && outcome === 'done') {
    const verb = action === 'switch_tab' ? 'Switched to' : 'Closed';
    const tail = action === 'close_tab' && result.navigation !== undefined ? ' · last tab went to Home instead' : '';
    return `${verb} tab ${short(text(result, 'tab_id'), 24)}${tail}`;
  }
  if (action === 'close_tab' && outcome === 'pending') {
    return text(result, 'error_code') === 'close_waits_on_dialog' ? 'The page asks before it closes · Leave this page? is open' : 'Close requested · the tab has not closed yet';
  }
  // A scroll result leads with its plain observed outcome (moved, no effect, unconfirmed).
  if (action === 'scroll' && text(result, 'message')) return text(result, 'message');
  if (outcome === 'issued') {
    if (action === 'scroll') {
      const direction = text(result, 'direction'); const amount = count(result.amount);
      const movement = result.readback_status === 'observed_changed' ? 'page offset changed' : result.readback_status === 'observed_unchanged' ? 'page offset unchanged' : 'page offset could not be read';
      return `${direction}${amount === null ? '' : ` ${amount}px`} · ${movement}`;
    }
    if (action === 'click_selector') return `${pageName(result) || 'Click sent'} · page effect not observed`;
    if (action === 'type_into_selector') {
      const status = text(result, 'readback_status');
      if (status === 'observed') return typeof result.readback === 'string' && result.readback === '' ? 'Typing issued; field read back empty' : 'Typing issued; value read back';
      if (status === 'withheld') {
        const key = text(result, 'readback_withheld_reason');
        const reason = Object.prototype.hasOwnProperty.call(withheldReadbackLabels, key) ? withheldReadbackLabels[key] : undefined;
        return `Typing issued; readback withheld${reason ? ` (${reason})` : ''}`;
      }
      if (status === 'failed') return 'Typing issued; readback failed';
      if (status === 'unavailable') return 'Typing issued; readback unavailable';
      return 'Typing issued; value not read back';
    }
    if (action === 'new_tab') return `${pageName(result) || 'Tab created'} · loading not confirmed`;
    if (['navigate', 'back', 'forward', 'reload'].includes(action)) {
      // Results now carry url/title/loading/http_status at the top level; saved transcripts nest them in observed_state.
      const observed = browserResultRow(result.observed_state) ?? result;
      const name = pageName(observed) || pageName(result);
      const http = count(observed?.http_status);
      return [name, http === null ? '' : `HTTP ${http}`, observed?.loading === true ? 'loading observed' : 'command sent'].filter(Boolean).join(' · ');
    }
  }
  if (action === 'read_accessibility_tree') {
    const nodes = Array.isArray(result.nodes) ? result.nodes.length : count(result.node_count);
    if (nodes !== null) return `${nodes} accessibility nodes read`;
  }
  if (action === 'audit_accessibility') {
    const violations = count(result.violation_count); const incomplete = count(result.incomplete_count);
    if (violations !== null) return `${violations} accessibility ${violations === 1 ? 'issue' : 'issues'}${incomplete ? ` · ${incomplete} checks need review` : ''}${result.truncated === true ? ' · output truncated' : ''}`;
  }
  if (action === 'measure_contrast') {
    const ratio = count(result.ratio);
    if (ratio !== null) return `${ratio.toFixed(2)}:1 contrast${text(result, 'selector') ? ` · ${short(text(result, 'selector'))}` : ''}`;
    const reason = text(result, 'reason');
    if (reason) return `Contrast unavailable · ${short(reason.replace(/_/g, ' '))}`;
  }
  const summary = text(result, 'summary') || text(result, 'message');
  return summary ? short(summary, 100) : 'Saved browser result could not be summarized';
}
