export type ExecutionMode = 'ordinary' | 'native_agent' | string;
import type { PermissionTier, ResolvedPermissionTier } from './permissionTierProjection';
import type { AccountPlanCreditPatch } from './planCreditWire';
import type { MCPSandbox, PagePermissionRule, SecurityConfig } from './securityWire';

export interface RequestLimitScope {
  readonly account_id: string;
  readonly route_instance_id: string;
  readonly model_binding_id?: string;
  readonly vendor_model_id?: string;
  readonly execution_mode?: ExecutionMode;
  readonly billing_lane_id: string;
  readonly intended_class: string;
}

export interface RequestLimitRule {
  readonly policy_id: string;
  readonly scope: RequestLimitScope;
  readonly enabled: boolean;
  readonly request_limit: number;
  readonly window_start: string;
  readonly window_end: string;
  readonly inactive_reason?: string;
}

export interface TimeLimitRule {
  readonly policy_id: string;
  readonly scope: RequestLimitScope;
  readonly enabled: boolean;
  readonly limit_milliseconds: number;
  readonly window_start: string;
  readonly window_end: string;
  readonly inactive_reason?: string;
}

export interface MoneyLimitRule {
  readonly policy_id: string;
  readonly scope: RequestLimitScope;
  readonly enabled: boolean;
  readonly limit_amount: string;
  readonly currency: string;
  readonly window_start: string;
  readonly window_end: string;
  readonly inactive_reason?: string;
}

export interface RequestTarget {
	readonly scope: RequestLimitScope;
	readonly label: string;
	readonly account_label: string;
	readonly model: string;
	readonly execution_mode: ExecutionMode;
	readonly current_observed: boolean;
}

export interface RequestTargetsView {
  readonly config_revision: number;
  readonly targets: readonly RequestTarget[];
  readonly completeness: 'complete' | 'partial';
  readonly reason?: string;
}

// A standing agent is its agent_def entry plus the soul, role and
// agent_instructions entries it names in the Palace agents database (Jeff,
// 2026-10-27). revision is the agent_def entry number.
export interface StandingAgentDefinition {
  readonly standing_agent_id: string;
  readonly revision: number;
  readonly display_name: string;
  readonly enabled: boolean;
  readonly default_model_binding_id: string;
  readonly agent_def_entry: number;
  readonly soul_entry?: number;
  readonly role_entry?: number;
  readonly agent_instructions_entry?: number;
  readonly standing?: boolean;
  readonly model?: string;
  readonly contextWindow?: number;
}

export interface StandingAgentRefusal {
  readonly standing_agent_id: string;
  readonly revision: number;
  readonly code: string;
  readonly cause: string;
}

export interface StandingAgentElection { readonly database: string; readonly memory_id: number; readonly expected_updated_at: string }

export interface StandingAgentElectionEdit {
  readonly standing_agent_id: string;
  readonly expected_definition_revision: number;
  readonly election: StandingAgentElection;
}
export type StandingAgentEdit = StandingAgentElectionEdit;

export type PageAccessibilityPolicy = '' | 'auto' | 'none';
export type OnboardingPreference = '' | 'completed' | 'skipped';

export interface ContextCompactionSettings {
  readonly blorp_reserve_tokens: number;
  readonly window_margin_fraction: number;
  readonly warn_at: number;
  readonly hard_at: number;
}

export interface GeneralSettings {
  readonly default_permission_tier: PermissionTier;
  readonly show_thinking_by_default: boolean | null;
  readonly browser_sidebar_collapsed_by_default: boolean | null;
  readonly browser_search_url_prefix: string;
  readonly browser_sidebar_width: number;
  readonly workspace_root: string;
  readonly browser_homepage: string;
  readonly logging_level: string;
  readonly logging_format: string;
  readonly logging_file_path: string;
  readonly logging_retention_budget_bytes: number;
  readonly session_mode: string;
 readonly onboarding: OnboardingPreference;
 readonly page_accessibility_policy: PageAccessibilityPolicy;
  readonly max_tokens: number;
  readonly session_budget_tokens: number;
  readonly thinking_level: string;
  readonly temperature: number;
  readonly editor_executable: string;
  readonly editor_arguments: readonly string[];
  readonly memory_database_directory: string;
  readonly memory_default_database: string;
  readonly memory_embedding_ollama_url: string;
  readonly memory_embedding_model: string;
  readonly memory_embedding_keep_alive: string;
  readonly memory_embedding_timeout: number;
  readonly context_compaction: ContextCompactionSettings;
}

export interface GeneralPatch {
  readonly show_thinking_by_default?: boolean;
  readonly browser_sidebar_collapsed_by_default?: boolean;
  readonly browser_search_url_prefix?: string;
  readonly browser_sidebar_width?: number;
  readonly workspace_root?: string;
  readonly browser_homepage?: string;
  readonly logging_level?: string;
  readonly logging_format?: string;
  readonly logging_file_path?: string;
  readonly logging_retention_budget_bytes?: number;
  readonly session_mode?: string;
 readonly onboarding?: OnboardingPreference;
 readonly page_accessibility_policy?: PageAccessibilityPolicy;
  readonly max_tokens?: number;
  readonly session_budget_tokens?: number;
  readonly thinking_level?: string;
  readonly temperature?: number;
  readonly editor_executable?: string;
  readonly editor_arguments?: readonly string[];
  readonly memory_database_directory?: string;
  readonly memory_default_database?: string;
  readonly memory_embedding_ollama_url?: string;
  readonly memory_embedding_model?: string;
  readonly memory_embedding_keep_alive?: string;
  readonly memory_embedding_timeout?: number;
  readonly context_compaction?: ContextCompactionSettings;
}

export interface ConfigView {
	readonly composer?: { readonly send_hold_ms: number };
	readonly composer_permission_tier?: ResolvedPermissionTier;
  readonly exec_runtimes: Readonly<Record<string, string>>;
  readonly exec_runtime_state?: ExecRuntimeSnapshot;
  readonly revision: number;
  readonly rules: readonly RequestLimitRule[];
  readonly time_rules: readonly TimeLimitRule[];
  readonly money_rules: readonly MoneyLimitRule[];
  readonly debug_modules: readonly string[];
  readonly skills_directories: readonly string[];
  readonly palace_tool_faces: readonly PalaceToolFaceConfig[];
  readonly palace_profiles: readonly PalaceProfile[];
  readonly mcp_servers: readonly MCPServerView[];
  readonly review_co_author_lines: readonly string[];
  readonly debug_module_registry: readonly string[];
  readonly standing_agents: readonly StandingAgentDefinition[];
  readonly standing_agent_refusals?: readonly StandingAgentRefusal[];
  readonly credential_store?: string;
  readonly credential_notices?: readonly string[];
  readonly general: GeneralSettings;
  readonly accounts: readonly ConfigAccount[];
  readonly security: SecurityConfig; readonly page_permissions: readonly PagePermissionRule[];
}

export interface PalaceProfileRoles {
  readonly personal: string; readonly shared: string; readonly about: string;
  readonly project: string; readonly sessions: string; readonly handoff: string;
}
export interface PalaceProfile { readonly name: string; readonly databases: readonly string[]; readonly standing: boolean; readonly roles?: PalaceProfileRoles }
export interface MCPServerConfig {
  readonly name: string; readonly enabled: boolean; readonly transport: 'stdio' | 'streamable-http' | 'sse';
  readonly command?: string; readonly arguments?: readonly string[]; readonly working_directory?: string; readonly url?: string;
  readonly environment?: Readonly<Record<string, string>>; readonly environment_from?: Readonly<Record<string, string>>;
  readonly header_environment?: Readonly<Record<string, string>>; readonly bearer_token_environment?: string; readonly sandbox?: MCPSandbox;
}
export interface MCPServerView extends Omit<MCPServerConfig, 'environment'> { readonly environment_keys: readonly string[]; readonly url_redacted: boolean }
export interface MCPServerPatch extends MCPServerConfig { readonly preserve_url?: boolean }

export type PalaceAccessLevel = 'none' | 'read' | 'write';
export interface PalaceFaceAccess { readonly default?: PalaceAccessLevel; readonly databases?: Readonly<Record<string, PalaceAccessLevel>> }
export interface PalaceToolFaceConfig {
  readonly id: string; readonly enabled: boolean; readonly label: string; readonly listen: string;
  readonly families: readonly string[]; readonly hook_enabled: boolean; readonly access: PalaceFaceAccess;
  readonly role?: string; readonly allow_remote?: boolean;
}
export interface PalaceFaceState {
  readonly configured: boolean; readonly serving: boolean; readonly id?: string; readonly label: string;
  readonly listen: string; readonly address?: string; readonly previous_address?: string;
  readonly families: readonly string[]; readonly unavailable?: readonly string[]; readonly hook_enabled: boolean;
  readonly access?: PalaceFaceAccess; readonly config_revision: number; readonly cause?: string; readonly source?: string;
  readonly role?: string; readonly allow_remote?: boolean;
}

export interface ExecRuntimeObservation {
  readonly runtime_id: string;
  readonly state: string;
  readonly executable?: string;
  readonly source?: string;
  readonly cause?: string;
}

export interface ExecRuntimeSnapshot {
  readonly config_revision: number;
  readonly observed_at: string;
  readonly runtimes: readonly ExecRuntimeObservation[];
}

export interface ConfigAccount {
  readonly account_id: string; readonly vendor_id: string; readonly label: string;
  readonly shortname: string; readonly shortname_explicit: boolean; readonly enabled: boolean;
  /** Opted into the model's full documented input window past its long-context price tier. */
  readonly full_input_window: boolean;
  /** Opted into OpenAI's hosted image generation (bills per image). */
  readonly image_generation: boolean;
}
export interface AccountShortnamePatch {
  readonly account_id: string; readonly shortname: string;
}
export interface AccountFullInputWindowPatch { readonly account_id: string; readonly full_input_window: boolean }
export interface AccountImageGenerationPatch { readonly account_id: string; readonly image_generation: boolean }
export interface ConversationPermissionTierPatch { readonly conversation_id: string; readonly tier?: PermissionTier }

export interface ConfigApplyReceipt {
  readonly command_id: string;
  readonly expected_revision: number;
  readonly observed_revision: number;
  readonly resulting_revision: number | null;
  readonly outcome: string;
  readonly error_code?: string;
  readonly message: string;
  readonly consumer_errors: readonly string[];
}

export interface RequestPolicySummary {
  readonly scope: RequestLimitScope;
  readonly window_start: string;
  readonly window_end: string;
  readonly as_of: string;
  readonly occupied: number;
  readonly possible_effect: number;
  readonly reserved: number;
  readonly held: number;
  readonly released: number;
  readonly completeness: string;
  readonly reason: string;
}

export interface TimePolicyGap { readonly reason: string; readonly attempt_count: number; readonly sample_attempt_ids: readonly string[] }
export interface TimePolicySummary {
  readonly scope: RequestLimitScope; readonly window_start: string; readonly window_end: string; readonly as_of: string;
  readonly revision: number; readonly elapsed_milliseconds: number; readonly complete: boolean; readonly scanned_attempts: number;
  readonly qualified_intervals: number; readonly open_intervals: number; readonly no_effect_attempts: number;
  readonly gaps: readonly TimePolicyGap[]; readonly has_more: boolean;
}

export interface MoneyPolicyGap { readonly reason: string; readonly attempt_count: number; readonly sample_attempt_ids: readonly string[] }
export interface MoneyPolicyEstimateReference { readonly attempt_id: string; readonly estimate_id: string; readonly pricing_snapshot_id: string; readonly measurement_fingerprint: string }
export interface MoneyPolicySummary {
  readonly scope: RequestLimitScope; readonly window_start: string; readonly window_end: string; readonly currency: string; readonly as_of: string;
  readonly revision: number; readonly amount: string | null; readonly valued_subtotal: string; readonly complete: boolean;
  readonly scanned_attempts: number; readonly valued_attempts: number; readonly no_effect_attempts: number;
  readonly gaps: readonly MoneyPolicyGap[]; readonly has_more: boolean; readonly estimate_references: readonly MoneyPolicyEstimateReference[];
  readonly estimate_reference_count: number; readonly estimate_references_has_more: boolean; readonly estimate_source_digest?: string;
}

export interface RequestPolicyClient {
  readonly readConfig: (conversationId?: string) => Promise<ConfigView>;
  readonly readRequestTargets: () => Promise<RequestTargetsView>;
  readonly applyConfig: (payload: { readonly command_id?: string; readonly expected_revision: number; readonly patch: { readonly composer?: { readonly send_hold_ms: number }; readonly request_limit?: RequestLimitRule; readonly time_limit?: TimeLimitRule; readonly money_limit?: MoneyLimitRule; readonly standing_agent?: StandingAgentEdit; readonly conversation_permission_tier?: ConversationPermissionTierPatch; readonly general?: GeneralPatch; readonly account_shortname?: AccountShortnamePatch; readonly account_full_input_window?: AccountFullInputWindowPatch; readonly account_image_generation?: AccountImageGenerationPatch; readonly account_plan_credit?: AccountPlanCreditPatch; readonly debug_modules?: readonly string[]; readonly skills_directories?: readonly string[]; readonly palace_tool_faces?: readonly PalaceToolFaceConfig[]; readonly palace_profiles?: readonly PalaceProfile[]; readonly mcp_servers?: readonly MCPServerPatch[]; readonly review_co_author_lines?: readonly string[]; readonly exec_runtimes?: Readonly<Record<string, string>>; readonly security?: SecurityConfig; readonly page_permission?: { readonly origin: string; readonly permission: string; readonly decision?: 'allow' | 'block' } } }) => Promise<ConfigApplyReceipt>;
  readonly policySummary: (payload: { readonly scope: RequestLimitScope; readonly window_start: string; readonly window_end: string }) => Promise<RequestPolicySummary>;
  readonly timePolicySummary: (payload: { readonly scope: RequestLimitScope; readonly window_start: string; readonly window_end: string }) => Promise<TimePolicySummary>;
  readonly moneyPolicySummary: (payload: { readonly scope: RequestLimitScope; readonly window_start: string; readonly window_end: string; readonly currency: string }) => Promise<MoneyPolicySummary>;
}
