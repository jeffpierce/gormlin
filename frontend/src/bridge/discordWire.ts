export interface DiscordAdminSettings {
  readonly revision: number;
  readonly enabled: boolean;
  readonly configured: boolean;
  readonly operator_id: string;
  readonly dm_channel_id: string;
  readonly bot_id?: string;
  readonly credential_reference_id?: string;
  readonly credential_generation?: number;
  readonly connection_state: string;
  readonly observed_at?: string;
  readonly cause?: string;
}

export interface DiscordAdminReceipt {
  readonly command_id: string;
  readonly outcome: string;
  readonly message: string;
  readonly revision: number;
  readonly credential_reference_id?: string;
  readonly credential_generation?: number;
}

export interface DiscordDelivery {
  readonly delivery_id: string;
  readonly conversation_id: string;
  readonly frame_id: string;
  readonly sequence: number;
  readonly destination: { readonly bot_id: string; readonly operator_id: string; readonly dm_channel_id: string; readonly binding_revision: number; readonly config_revision: number };
  readonly chunks: readonly { readonly ordinal: number; readonly nonce: string; readonly content: string; readonly attachments: readonly { readonly filename: string; readonly media_type: string; readonly size: number }[] }[];
  readonly remote_message_ids: readonly string[];
  readonly status: string;
  readonly cause?: string;
  readonly created_at?: string;
  readonly updated_at?: string;
}

export interface DiscordDeliveryAttempt {
  readonly attempt_id: string;
  readonly status: string;
  readonly observed_config_revision: number;
  readonly credential_generation: number;
  readonly remote_message_ids: readonly string[];
  readonly cause?: string;
  readonly started_at: string;
  readonly finished_at?: string;
}

export interface DiscordDeliveryHistoryItem {
  readonly delivery: DiscordDelivery;
  readonly attempts: readonly DiscordDeliveryAttempt[];
}

export interface DiscordDeliveryHistoryPage {
  readonly items: readonly DiscordDeliveryHistoryItem[];
  readonly next_before_delivery_id?: string;
}

export interface DiscordAdminClient {
  readonly readDiscordAdmin: () => Promise<DiscordAdminSettings>;
  readonly applyDiscordAdmin: (settings: {
    readonly expected_revision: number;
    readonly enabled: boolean;
    readonly operator_id: string;
    readonly dm_channel_id: string;
    readonly bot_token?: string;
    readonly replace_credential?: boolean;
  }) => Promise<DiscordAdminReceipt>;
  readonly readDiscordDeliveryHistory: (beforeDeliveryId?: string) => Promise<DiscordDeliveryHistoryPage>;
  readonly rerouteDiscordDelivery: (deliveryId: string) => Promise<DiscordDelivery>;
}
