export type EnrollmentRoute = 'gemini.api.generate-content' | 'ollama.local.proxy' | 'ollama.subscription.cloud-http'
  | 'ollama.subscription.local-relay' | 'anthropic.subscription.messages' | 'openai.subscription.app-server'
  | 'anthropic.api.messages' | 'openai.api.http';
export interface ProviderEnrollment {
  readonly command_id: string;
  readonly expected_revision: number;
  readonly route_type_id: EnrollmentRoute;
  readonly execution_mode?: 'ordinary' | 'native_agent';
  readonly native_executable?: string;
  readonly native_installation_path?: string;
  readonly account_id: string;
  readonly account_label: string;
  readonly account_purpose: string;
  readonly billing_lane_id: string;
  readonly billing_lane_label: string;
  readonly route_instance_id: string;
  readonly route_label: string;
  readonly credential_source_id: string;
  readonly credential_reference_id: string;
  readonly base_url: string;
  readonly environment_name: string;
  readonly local_only: boolean;
  readonly model_binding_id: string;
  readonly vendor_model_id: string;
  readonly binding_label: string;
}
export type ProviderEnrollmentDraft = Omit<ProviderEnrollment, 'command_id' | 'account_id' | 'billing_lane_id'
  | 'route_instance_id' | 'credential_source_id' | 'credential_reference_id' | 'model_binding_id'>;
