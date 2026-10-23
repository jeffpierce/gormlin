import type { EnrollmentRoute } from './providerEnrollmentWire';
import type { ProviderTopologyPayload } from './providerAdminWire';
import { parseProviderTopology } from './providerAdminRequests';
import { enrollmentText, validEnrollmentSource } from './providerEnrollmentRequests';
import { parseProviderConnectionCancel } from './providerConnectionCancel';
import { publishProviderModelInvalidation } from './providerModelInvalidationEvents';

export const PROVIDER_ROUTE_ENROLL = 'gormlin.provider.route-enroll.v2' as const;
export interface ProviderRouteEnrollment {
  readonly command_id: string;
  readonly route_type_id: EnrollmentRoute;
  readonly execution_mode: 'ordinary' | 'native_agent';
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
}
export interface ProviderRouteEnrollmentReply {
  readonly schema_version: typeof PROVIDER_ROUTE_ENROLL;
  readonly command_id: string;
  readonly receipt_id: string;
  readonly resulting_revision: number;
  readonly account_id: string;
  readonly route_instance_id: string;
  readonly credential_reference_id: string;
  readonly topology: ProviderTopologyPayload;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const object = (value: unknown): Record<string, unknown> | null =>
  value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : null;
const required = ['command_id', 'route_type_id', 'account_id', 'account_label', 'account_purpose',
  'billing_lane_id', 'billing_lane_label', 'route_instance_id', 'route_label',
  'credential_source_id', 'credential_reference_id'] as const;
const allowed = new Set([...required, 'execution_mode', 'native_executable', 'native_installation_path',
  'base_url', 'environment_name', 'local_only']);

export function validProviderRouteEnrollment(value: unknown): value is ProviderRouteEnrollment {
  const x = object(value);
  return x !== null && Object.keys(x).every((key) => allowed.has(key))
    && required.every((key) => enrollmentText(x[key]))
    && (x.execution_mode === 'ordinary' || x.execution_mode === 'native_agent')
    && validEnrollmentSource(x)
    && new TextEncoder().encode(JSON.stringify(x)).length <= 16384;
}

export function providerRouteEnrollmentRequests(request: Request) {
  return {
    async cancelProviderRouteEnrollment(commandID: string) {
      if (!enrollmentText(commandID)) throw new Error('The connection command identity is invalid.');
      return parseProviderConnectionCancel(await request('command', PROVIDER_ROUTE_ENROLL,
        { action: 'cancel', command_id: commandID }, [PROVIDER_ROUTE_ENROLL]), PROVIDER_ROUTE_ENROLL, commandID);
    },
    async enrollProviderRoute(command: ProviderRouteEnrollment): Promise<ProviderRouteEnrollmentReply> {
      if (!validProviderRouteEnrollment(command)) throw new Error('Route enrollment fields or source policy are invalid. Nothing was sent.');
      const raw = object(await request('command', PROVIDER_ROUTE_ENROLL, { ...command }, [PROVIDER_ROUTE_ENROLL], 0));
      if (!raw || raw.schema_version !== PROVIDER_ROUTE_ENROLL || raw.command_id !== command.command_id
        || raw.account_id !== command.account_id || raw.route_instance_id !== command.route_instance_id
        || raw.credential_reference_id !== command.credential_reference_id || !enrollmentText(raw.receipt_id)
        || !Number.isSafeInteger(raw.resulting_revision) || Number(raw.resulting_revision) < 1) {
        throw new Error('The provider did not return a valid account connection result.');
      }
      const topology = parseProviderTopology(raw.topology);
      const reply: ProviderRouteEnrollmentReply = { schema_version: PROVIDER_ROUTE_ENROLL, command_id: command.command_id,
        receipt_id: raw.receipt_id, resulting_revision: raw.resulting_revision as number,
        account_id: command.account_id, route_instance_id: command.route_instance_id,
        credential_reference_id: command.credential_reference_id, topology };
      publishProviderModelInvalidation({ cause: 'account_added', accountId: reply.account_id,
        configurationRevision: reply.resulting_revision });
      return reply;
    },
  };
}
