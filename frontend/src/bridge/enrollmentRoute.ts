/**
 * The route vocabulary the Add-account page speaks. route_type_id is a free
 * string on the wire; the host accepts these dotted names as aliases of its
 * registered RT-* route type ids (internal/providerhost/enrollment_route.go).
 */
export type EnrollmentRoute = 'gemini.api.generate-content' | 'ollama.local.proxy' | 'ollama.subscription.cloud-http'
  | 'ollama.subscription.local-relay' | 'anthropic.subscription.messages' | 'openai.subscription.app-server'
  | 'anthropic.api.messages' | 'openai.api.http' | 'openai.subscription.responses';
