import type { TurnRoute } from '../bridge/generated/turnRoute.gen';
import { modelDisplayName } from './modelDisplayName';
import { AllowanceNotice, AllowancePill } from './AllowancePill';
import './TurnRouteLabel.css';

/*
 * Which account (payer) and model answered one past turn, as recorded when the
 * turn was admitted - so a reply after a mid-conversation switch still says
 * who billed it. The account name is the one the account had then.
 */

const payerWord = (intendedClass: string): string => {
  if (intendedClass.includes('subscription')) return 'subscription';
  if (intendedClass.includes('metered') || intendedClass.includes('api')) return 'API';
  if (intendedClass.includes('local')) return 'local';
  return intendedClass;
};

export function TurnRouteLabel({ route }: { readonly route?: TurnRoute }) {
  if (!route) return null;
  const modelId = route.vendor_model_id || route.model_binding_id;
  const model = modelDisplayName(modelId);
  const account = route.account_label || route.account_id;
  const payer = payerWord(route.intended_class);
  // "Claude subscription · subscription" says the payer twice: the word shows only when the account name lacks it.
  const showPayer = payer !== '' && !account.toLowerCase().includes(payer.toLowerCase());
  const title = `Answered by ${model}${model !== modelId ? ` (${modelId})` : ''} on ${account}${payer ? ` (${payer})` : ''}. Payer lane ${route.billing_lane_id}; route ${route.route_type_id}`
    + `${route.attempts > 1 ? `; ${route.attempts} attempts` : ''}${route.accounts_changed ? '; attempts used more than one account' : ''}.`;
  return <>
    <span className="gormlinTranscript__turnRoute" title={title} aria-label={title}>
    {model} · {account}{showPayer && <> · <span className="gormlinTranscript__turnPayer" data-payer={payer}>{payer}</span></>}{route.accounts_changed ? ' · account changed during this turn' : ''}
    </span>
    <AllowancePill allowance={route.allowance} />
    <AllowanceNotice allowance={route.allowance} />
  </>;
}

/** The assistant messages that carry a turn's label: the first one shown for each operation. */
export function firstAssistantPerOperation(messages: ReadonlyArray<{ readonly id: string; readonly role: string;
  readonly chronology?: { readonly operationId?: string; readonly groupId: string } }>): ReadonlySet<string> {
  const seen = new Set<string>();
  const out = new Set<string>();
  for (const message of messages) {
    const id = message.chronology?.operationId;
    if (message.role !== 'assistant' || !id || seen.has(id) || message.chronology?.groupId.startsWith('notice:')) continue;
    seen.add(id);
    out.add(message.id);
  }
  return out;
}
