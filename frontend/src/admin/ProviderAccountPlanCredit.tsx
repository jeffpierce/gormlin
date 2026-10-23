import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopologyAccount } from '../bridge/providerAdminWire';
import type { OllamaPlanCreditPlan } from '../bridge/planCreditWire';
import { isFiniteMoneyDecimal } from '../bridge/moneyPolicyWire';
import { adminErrorText } from './adminErrorText';
import './providerPlanCredit.css';

type PlanChoice = OllamaPlanCreditPlan | '';
const PLAN_OPTIONS: readonly { value: PlanChoice; label: string }[] = [
  { value: '', label: 'Plan not set' }, { value: 'free', label: 'Free' }, { value: 'pro', label: 'Pro' },
  { value: 'max', label: 'Max' }, { value: 'team', label: 'Team' }, { value: 'custom', label: 'Custom' },
];

export function ProviderAccountPlanCredit({ client, account, revision, onSaved }: {
  readonly client: HostClient;
  readonly account: ProviderTopologyAccount;
  readonly revision: number;
  readonly onSaved: () => Promise<unknown>;
}) {
  const [plan, setPlan] = useState<PlanChoice>(account.plan_credit_plan ?? '');
  const [billingDay, setBillingDay] = useState(account.plan_credit_billing_day === undefined ? '' : String(account.plan_credit_billing_day));
  const [customAmount, setCustomAmount] = useState(account.plan_credit_custom_amount ?? '');
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  useEffect(() => {
    setPlan(account.plan_credit_plan ?? '');
    setBillingDay(account.plan_credit_billing_day === undefined ? '' : String(account.plan_credit_billing_day));
    setCustomAmount(account.plan_credit_custom_amount ?? '');
  }, [account.plan_credit_plan, account.plan_credit_billing_day, account.plan_credit_custom_amount]);

  const save = async () => {
    if (busy || revision <= 0) return;
    const day = billingDay.trim() === '' ? undefined : Number(billingDay);
    if (day !== undefined && (!Number.isInteger(day) || day < 1 || day > 31)) { setMessage('Billing day must be from 1 to 31.'); return; }
    if (plan === 'custom' && (!isFiniteMoneyDecimal(customAmount) || Number(customAmount) <= 0)) {
      setMessage('Custom credit must be a positive dollar amount.'); return;
    }
    setBusy(true); setMessage('');
    try {
      const receipt = await client.applyConfig({ command_id: crypto.randomUUID(), expected_revision: revision,
        patch: { account_plan_credit: { account_id: account.account_id, plan, ...(plan ? (day === undefined ? {} : { billing_day: day }) : {}),
          ...(plan === 'custom' ? { custom_amount: customAmount } : {}) } } });
      if (receipt.outcome !== 'applied') { setMessage(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      await onSaved();
      setMessage(plan === '' ? 'Plan credit setting removed.' : 'Plan credit setting saved.');
    } catch (error) { setMessage(adminErrorText(error, 'Plan credit setting could not be saved.')); }
    finally { setBusy(false); }
  };

  return <div className="providerAccounts__planCredit">
    <div className="providerAccounts__planCreditControls">
      <label>Ollama plan<select value={plan} disabled={busy || revision <= 0} onChange={(event) => setPlan(event.target.value as PlanChoice)}>
        {PLAN_OPTIONS.map((option) => <option key={option.value || 'unset'} value={option.value}>{option.label}</option>)}
      </select></label>
      {plan !== '' && <label>Billing day<input type="number" min={1} max={31} value={billingDay} disabled={busy || revision <= 0}
        aria-label={`Ollama billing day for ${account.label}`} onChange={(event) => setBillingDay(event.target.value)} /></label>}
      {plan === 'custom' && <label>Monthly credit (USD)<input inputMode="decimal" value={customAmount} disabled={busy || revision <= 0}
        aria-label={`Custom monthly Ollama credit for ${account.label}`} onChange={(event) => setCustomAmount(event.target.value)} /></label>}
      <button type="button" className="providerAccounts__smallAction" disabled={busy || revision <= 0} onClick={() => void save()}>Save plan credit</button>
    </div>
    {message && <span role="status" className="providerAccounts__meta">{message}</span>}
  </div>;
}
