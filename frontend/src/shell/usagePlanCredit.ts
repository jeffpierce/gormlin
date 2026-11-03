import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import type { UsageSummaryView } from '../usage/usageClient';
import { OLLAMA_RATE_PROVENANCE } from '../usage/usageOllamaProvenance';
import { planCreditPeriodLine } from '../usage/planCreditText';

const OLLAMA_SUBSCRIPTION_ROUTES = new Set([
  'RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP', 'RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY',
]);

export function selectedOllamaPlanCreditDetail(args: {
  readonly selectedRouteModel?: RouteModelChoice;
  readonly topology?: ProviderTopologyObservation;
  readonly reply: UsageSummaryView | null;
  readonly stale: boolean;
}): string | undefined {
  const { selectedRouteModel, topology, reply, stale } = args;
  const routeType = selectedRouteModel?.route_type_id;
  const accountId = selectedRouteModel?.account_id;
  if (stale || !accountId || !routeType || !OLLAMA_SUBSCRIPTION_ROUTES.has(routeType)) return undefined;
  const projection = reply?.plan_credits?.find((item) => item.account_id === accountId)?.plan_credit;
  if (projection) return planCreditPeriodLine(projection);
  const plan = !topology?.stale ? topology?.view?.accounts.find((item) => item.account_id === accountId)?.plan_credit_plan : undefined;
  return plan && plan !== 'free'
    ? `Ollama ${plan === 'custom' ? 'Custom' : plan[0].toUpperCase() + plan.slice(1)} plan credit unavailable · ${OLLAMA_RATE_PROVENANCE}`
    : undefined;
}
