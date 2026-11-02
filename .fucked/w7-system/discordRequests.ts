import { Schema } from './schemaNames';
import type { DiscordAdminClient, DiscordAdminReceipt, DiscordAdminSettings, DiscordDelivery, DiscordDeliveryAttempt, DiscordDeliveryHistoryPage, DiscordDeliveryHistoryItem } from './discordWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Obj = Record<string, unknown>;

function object(value: unknown, label: string): Obj {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Obj;
}

function text(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
}

function optionalText(value: unknown, label: string): string | undefined {
  return value === undefined ? undefined : text(value, label);
}

function integer(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed ${label}.`);
  return value as number;
}

function list(value: unknown, label: string): unknown[] {
  if (!Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value;
}

function parseDelivery(value: unknown): DiscordDelivery {
  const item = object(value, 'Discord delivery');
  const dest = object(item.destination, 'Discord destination');
  const chunks = list(item.chunks, 'Discord chunks').map((raw, index) => {
    const chunk = object(raw, `Discord chunk ${index}`);
    const attachments = chunk.attachments === undefined ? [] : list(chunk.attachments, 'Discord render attachments').map((entry, fileIndex) => {
      const file = object(entry, `Discord attachment ${fileIndex}`);
      return { filename: text(file.filename, 'Discord attachment filename'), media_type: text(file.media_type, 'Discord attachment media type'), size: integer(file.size, 'Discord attachment size') };
    });
    return { ordinal: integer(chunk.ordinal, 'Discord chunk ordinal'), nonce: text(chunk.nonce, 'Discord chunk nonce'), content: text(chunk.content, 'Discord chunk content'), attachments };
  });
  const ids = list(item.remote_message_ids, 'Discord remote message IDs').map((id) => text(id, 'Discord remote message ID'));
  return { delivery_id: text(item.delivery_id, 'Discord delivery id'), conversation_id: text(item.conversation_id, 'Discord conversation id'),
    frame_id: text(item.frame_id, 'Discord frame id'), sequence: integer(item.sequence, 'Discord sequence'),
    destination: { bot_id: text(dest.bot_id, 'Discord bot id'), operator_id: text(dest.operator_id, 'Discord operator id'),
      dm_channel_id: text(dest.dm_channel_id, 'Discord DM channel id'), binding_revision: integer(dest.binding_revision, 'Discord binding revision'), config_revision: integer(dest.config_revision, 'Discord config revision') },
    chunks, remote_message_ids: ids, status: text(item.status, 'Discord delivery status'),
    ...(optionalText(item.cause, 'Discord delivery cause') === undefined ? {} : { cause: item.cause as string }),
    ...(optionalText(item.created_at, 'Discord delivery creation time') === undefined ? {} : { created_at: item.created_at as string }),
    ...(optionalText(item.updated_at, 'Discord delivery update time') === undefined ? {} : { updated_at: item.updated_at as string }) };
}

function parseHistoryItem(value: unknown): DiscordDeliveryHistoryItem {
  const item = object(value, 'Discord delivery history item');
  const attempts = list(item.attempts, 'Discord attempts').map((raw, index): DiscordDeliveryAttempt => {
    const a = object(raw, `Discord attempt ${index}`);
    return { attempt_id: text(a.attempt_id, 'Discord attempt id'), status: text(a.status, 'Discord attempt status'),
      observed_config_revision: integer(a.observed_config_revision, 'Discord observed config revision'),
      credential_generation: integer(a.credential_generation, 'Discord credential generation'),
      remote_message_ids: list(a.remote_message_ids, 'Discord attempt remote IDs').map((id) => text(id, 'Discord remote ID')),
      started_at: text(a.started_at, 'Discord attempt start'),
      ...(optionalText(a.cause, 'Discord attempt cause') === undefined ? {} : { cause: a.cause as string }),
      ...(optionalText(a.finished_at, 'Discord attempt finish') === undefined ? {} : { finished_at: a.finished_at as string }) };
  });
  return { delivery: parseDelivery(item.delivery), attempts };
}

function parseSettings(value: unknown): DiscordAdminSettings {
  const item = object(value, 'Discord admin settings');
  if (typeof item.enabled !== 'boolean' || typeof item.configured !== 'boolean') throw new Error('Malformed Discord flags.');
  return {
    revision: integer(item.revision, 'Discord revision'), enabled: item.enabled, configured: item.configured,
    operator_id: text(item.operator_id, 'Discord operator id'), dm_channel_id: text(item.dm_channel_id, 'Discord DM channel id'),
    connection_state: text(item.connection_state, 'Discord connection state'),
    ...(optionalText(item.bot_id, 'Discord bot id') === undefined ? {} : { bot_id: item.bot_id as string }),
    ...(optionalText(item.credential_reference_id, 'Discord credential reference') === undefined ? {} : { credential_reference_id: item.credential_reference_id as string }),
    ...(item.credential_generation === undefined ? {} : { credential_generation: integer(item.credential_generation, 'Discord credential generation') }),
    ...(optionalText(item.observed_at, 'Discord observation time') === undefined ? {} : { observed_at: item.observed_at as string }),
    ...(optionalText(item.cause, 'Discord connection cause') === undefined ? {} : { cause: item.cause as string }),
  };
}

function parseReceipt(value: unknown): DiscordAdminReceipt {
  const item = object(value, 'Discord apply receipt');
  return {
    command_id: text(item.command_id, 'Discord command id'), outcome: text(item.outcome, 'Discord outcome'),
    message: text(item.message, 'Discord message'), revision: integer(item.revision, 'Discord revision'),
    ...(optionalText(item.credential_reference_id, 'Discord credential reference') === undefined ? {} : { credential_reference_id: item.credential_reference_id as string }),
    ...(item.credential_generation === undefined ? {} : { credential_generation: integer(item.credential_generation, 'Discord credential generation') }),
  };
}

export function discordRequests(request: Request): DiscordAdminClient {
  return {
    async readDiscordAdmin() {
      return parseSettings(await request('query', Schema.DiscordAdminRead, {}, [Schema.DiscordAdminRead], 20_000));
    },
    async applyDiscordAdmin(settings) {
      return parseReceipt(await request('command', Schema.DiscordAdminApply, {
        command_id: crypto.randomUUID(), ...settings,
      }, [Schema.DiscordAdminApply], 20_000));
    },
    async readDiscordDeliveryHistory(beforeDeliveryId) {
      const raw = object(await request('query', Schema.DiscordDeliveryHistory,
        beforeDeliveryId ? { before_delivery_id: beforeDeliveryId, limit: 25 } : { limit: 25 }, [Schema.DiscordDeliveryHistory], 20_000), 'Discord history page');
      return { items: list(raw.items, 'Discord history items').map(parseHistoryItem),
        ...(optionalText(raw.next_before_delivery_id, 'Discord history cursor') === undefined ? {} : { next_before_delivery_id: raw.next_before_delivery_id as string }) } satisfies DiscordDeliveryHistoryPage;
    },
    async rerouteDiscordDelivery(deliveryId) {
      const receipt = object(await request('command', Schema.DiscordDeliveryReroute,
        { command_id: crypto.randomUUID(), delivery_id: deliveryId }, [Schema.DiscordDeliveryReroute], 20_000), 'Discord reroute receipt');
      return parseDelivery(receipt);
    },
  };
}
