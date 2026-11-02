import { askUserRequests } from './askUserRequests';
import { containerRuntimeRequests } from './containerRuntimeRequests';
import { permissionGrantsRequests } from './permissionGrantsRequests';
import { webmcpRequests } from './webmcpRequests';
import { planRequests } from './planRequests';
import { alertsRequests } from './alertsClient';
import { goalsRequests } from './goalsRequests';
import { discordRequests } from './discordRequests';
import { goalEfficiencyRequests } from './goalEfficiencyRequests';
import { childResultRequests } from './childResultClient';
import { contextStatusRequests } from './contextStatusClient';
import { claudeCodeSetupRequests, type SchemaEvent } from './claudeCodeSetupClient';
import { codexInstallRequests } from './codexInstallClient';
import { conversationRequests } from './conversationRequests';
import { computerUseRequests } from './computerUseRequests';
import { conversationModelChoiceRequests } from './conversationModelChoiceRequests';
import { conversationWorkspaceRequests } from './conversationWorkspaceClient';
import { credentialDiscoveryRequests } from './credentialDiscoveryClient';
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
import { onboardingAPIKeyRequests } from './onboardingAPIKeyClient';
import { onboardingLocalRequests } from './onboardingLocalClient';
import { onboardingWorkspaceRequests } from './onboardingWorkspaceClient';
import { orphanRecoveryRequests } from './orphanRecoveryRequests';
import { palaceRequests } from './palaceClient';
import { providerAdminRequests } from './providerAdminClient';
import { providerModelsRequests } from './providerModelsClient';
import { providerRouteEnrollmentRequests } from './providerRouteEnrollmentClient';
import { providerAccountRequests } from './providerAccountClient';
import { turnRouteRequests } from './turnRouteClient';
import { pricingRequests } from '../pricing/pricingRequests';
import { recoveryRequests } from './recoveryRequests';
import { requestPolicyRequests } from './requestPolicyRequests';
import { policyParkRequests } from './policyParkRequests';
import { reviewRequests } from './reviewRequests';
import { runArtifactsRequests } from './runArtifactsRequests';
import { runReviewRequests } from './runReviewRequests';
import { sourceModelsRequests } from './sourceModelsClient';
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
    ...providerRouteEnrollmentRequests(request),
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
