import type { EnrollmentRoute } from '../bridge/enrollmentRoute';

// One authoritative statement of the source policy each route selects, so the
// form, the review section and the retained record cannot describe it
// differently. A named environment variable is the operator's whole selection:
// the host reads that one variable and nothing else. No sentence here asserts
// authentication, account ownership or billing before actual use.

const envRequiredRoutes: ReadonlyArray<EnrollmentRoute> = ['gemini.api.generate-content',
  'ollama.subscription.cloud-http', 'anthropic.api.messages', 'openai.api.http'];

export const enrollmentEnvRequired = (route: EnrollmentRoute): boolean => envRequiredRoutes.includes(route);
export const enrollmentEnvOptional = (route: EnrollmentRoute): boolean => route === 'anthropic.subscription.messages';
export const enrollmentEnvAccepted = (route: EnrollmentRoute): boolean =>
  enrollmentEnvRequired(route) || enrollmentEnvOptional(route);

export function enrollmentSourceKind(route: EnrollmentRoute, environmentName: string): string {
  switch (route) {
    case 'ollama.local.proxy': return 'ollama.local-endpoint-policy.v1';
    case 'ollama.subscription.local-relay': return 'ollama.local-account-observer.v1';
    case 'openai.subscription.app-server': return 'codex.chatgpt-captured-observer.v1';
    case 'openai.subscription.responses': return 'openai.subscription-siwc.v1';
    case 'anthropic.subscription.messages': return environmentName === ''
      ? 'anthropic.vendor-oauth-observer.v1' : 'anthropic.explicit-env-oauth-token.v1';
    case 'anthropic.api.messages': return 'anthropic.explicit-env-key.v1';
    case 'openai.api.http': return 'openai.explicit-env-key.v1';
    case 'gemini.api.generate-content': return 'gemini.explicit-env-key.v1';
    case 'ollama.subscription.cloud-http': return 'ollama.explicit-env-key.v1';
  }
}

const noClaim = 'Enrollment makes no authentication or billing claim before actual use.';

const envRouteNote: Readonly<Record<string, string>> = {
  'gemini.api.generate-content': 'Requests use the exact Google API HTTPS origin.',
  'ollama.subscription.cloud-http': 'Requests go directly to ollama.com; no local daemon hop.',
  'anthropic.api.messages': 'Requests use the exact https://api.anthropic.com origin on the metered API payer lane. This is a separate account and payer from any Claude subscription account.',
  'openai.api.http': 'Requests use the exact https://api.openai.com origin on the metered API payer lane. This is a separate account and payer from the Codex subscription account.',
};

export function enrollmentSourcePolicy(route: EnrollmentRoute, environmentName: string,
  nativeExecutable = ''): string {
  const kind = enrollmentSourceKind(route, environmentName);
  if (route === 'ollama.local.proxy') {
    return `Source: ${kind}. No secret or authorization header. The adapter must observe cloud disabled and qualify model locality before inference; enrollment does not configure or restart the daemon.`;
  }
  if (route === 'ollama.subscription.local-relay') {
    return `Source: ${kind}. The host observes and pins the signed-in Ollama account from this daemon via /api/me, then verifies that account before discovery and inference. Cloud models use the local relay and subscription billing; this is not local-only compute and no API key is entered.`;
  }
  if (route === 'openai.subscription.responses') {
    return `Source: ${kind}. Gormlin opens your external browser for ChatGPT authorization. No API key, executable or installation path is needed. ${noClaim}`;
  }
  if (route === 'openai.subscription.app-server') {
    return `Source: ${kind} from the configured Codex home; native executable is the exact literal path ${nativeExecutable || '(not entered)'}. The host checks that this file is available before preparing the route.`;
  }
  if (route === 'anthropic.subscription.messages' && environmentName === '') {
    return `Source: ${kind}. The host reads the configured Claude CLI credential file. No key, token, variable name or path is entered here. ${noClaim}`;
  }
  if (environmentName === '') {
    return `Source: not selected. Enter the environment variable name this route must read. No key value is entered here. ${noClaim}`;
  }
  if (route === 'anthropic.subscription.messages') {
    return `Source: ${kind}. The host reads only the variable named ${environmentName}, which must hold a long-lived Claude subscription token. The host never refreshes it and never reads the Claude CLI credential file for this account. ${noClaim}`;
  }
  return `Source: ${kind}. The host reads only the variable named ${environmentName}; its value is never entered, logged or retained by this page. ${envRouteNote[route] ?? ''} ${noClaim}`.replace('  ', ' ');
}
