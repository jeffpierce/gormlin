import { askUserRequests } from './askUserRequests';
import { containerRuntimeRequests } from './containerRuntimeRequests';
import { permissionGrantsRequests } from './permissionGrantsRequests';
import { webmcpRequests } from './webmcpRequests';
import { planRequests } from './planRequests';
import { alertsRequests } from './alertsRequests';
import { goalsRequests } from './goalsRequests';
import { discordRequests } from './discordRequests';
import { goalEfficiencyRequests } from './goalEfficiencyRequests';
import { childResultRequests } from './childResultRequests';
import { contextStatusRequests } from './contextStatusWire';
import { claudeCodeSetupRequests, type SchemaEvent } from './claudeCodeSetupRequests';
import { codexInstallRequests } from './codexInstallRequests';
import { conversationRequests } from './conversationRequests';
import { computerUseRequests } from './computerUseRequests';
import { conversationModelChoiceRequests } from './conversationModelChoiceRequests';
import { routePoolsRequests } from './routePoolsRequests';
import { conversationWorkspaceRequests } from './conversationWorkspaceRequests';
import { credentialDiscoveryRequests } from './credentialDiscoveryRequests';
import { dagRequests } from './dagRequests';
import { globalWorkRequests } from './globalWorkRequests';
import { heartbeatRequests } from './heartbeatRequests';
import { hostDiagnosticsRequests } from './hostDiagnosticsRequests';
import { imageImportRequests } from './imageImportRequests';
import { jobsRequests } from './jobsRequests';
import { jobFilesRequests } from './jobFilesRequests';
import { liveControlRequests } from './liveControlRequests';
import { mcpClientRequests } from './mcpClientRequests';
import { nativeCatalogRequests } from './nativeCatalogRequests';
import { nativeFilePickRequests } from './nativeFilePickRequests';
import { nativeZoomRequests } from './nativeZoomRequests';
import { onboardingAPIKeyRequests } from './onboardingAPIKeyRequests';
import { onboardingLocalRequests } from './onboardingLocalRequests';
import { onboardingWorkspaceRequests } from './onboardingWorkspaceRequests';
import { orphanRecoveryRequests } from './orphanRecoveryRequests';
import { palaceRequests } from './palaceRequests';
import { providerAdminRequests } from './providerAdminRequests';
import { providerModelsRequests } from './providerModelsRequests';
import { providerAccountRequests } from './providerAccountRequests';
import { turnRouteRequests } from './turnRouteRequests';
import { pricingRequests } from '../pricing/pricingRequests';
import { recoveryRequests } from './recoveryRequests';
import { requestPolicyRequests } from './requestPolicyRequests';
import { policyParkRequests } from './policyParkRequests';
import { reviewRequests } from './reviewRequests';
import { runArtifactsRequests } from './runArtifactsRequests';
import { runReviewRequests } from './runReviewRequests';
import { sourceModelsRequests } from './sourceModelsRequests';
import { teamsRequests } from './teamsRequests';
import { usageRequests } from '../usage/usageRequests';
import { usageHistoryRequests } from '../usage/usageHistoryRequests';
import { subscriptionComparisonRequests } from '../usage/subscriptionComparisonRequests';
import { billingReportRequests } from '../usage/billingReportRequests';
import { workerRosterRequests } from './workerRosterRequests';
import { uiEventRequests } from './uiEventRequests';
import { clipboardRequests } from './clipboardRequests';
export type RecoveryClient = ReturnType<typeof recoveryRequests>;
type EventListener = (event: SchemaEvent) => void;

export type ClientRequest = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export function composeClientRequests(request: ClientRequest, subscribeEvents: (fn: EventListener) => () => void, recovery: RecoveryClient) {
  return {
    ...askUserRequests(request),
    ...permissionGrantsRequests(request),
    ...containerRuntimeRequests(request),
    ...webmcpRequests(request),
    ...planRequests(request),
    ...hostDiagnosticsRequests(request),
    ...uiEventRequests(request),
    ...clipboardRequests(request),
    ...onboardingAPIKeyRequests(request),
    ...conversationWorkspaceRequests(request),
    ...onboardingWorkspaceRequests(request),
    ...onboardingLocalRequests(request),
    ...claudeCodeSetupRequests(request, subscribeEvents),
    ...codexInstallRequests(request),
    ...reviewRequests(request),
    ...runArtifactsRequests(request),
    ...runReviewRequests(request),
    ...alertsRequests(request),
    ...goalsRequests(request),
    ...discordRequests(request),
    ...goalEfficiencyRequests(request),
    ...palaceRequests(request),
    ...recovery,
    ...usageRequests(request),
    ...usageHistoryRequests(request),
    ...billingReportRequests(request),
    ...subscriptionComparisonRequests(request),
    ...pricingRequests(request),
    ...conversationRequests(request),
    ...computerUseRequests(request),
    ...conversationModelChoiceRequests(request),
    ...routePoolsRequests(request),
    ...requestPolicyRequests(request),
    ...policyParkRequests(request),
    ...orphanRecoveryRequests(request),
    ...imageImportRequests(request),
    ...jobsRequests(request),
    ...jobFilesRequests(request),
    ...teamsRequests(request),
    ...heartbeatRequests(request),
    ...providerAdminRequests(request),
    ...childResultRequests(request),
    ...contextStatusRequests(request),
    ...nativeCatalogRequests(request),
    ...dagRequests(request),
    ...liveControlRequests(request),
    ...mcpClientRequests(request),
    ...providerModelsRequests(request),
    ...providerAccountRequests(request),
    ...turnRouteRequests(request),
    ...credentialDiscoveryRequests(request),
    ...sourceModelsRequests(request),
    ...nativeFilePickRequests(request),
    ...nativeZoomRequests(request),
    ...globalWorkRequests(request),
    ...workerRosterRequests(request),
  };
}

export { recoveryRequests };
