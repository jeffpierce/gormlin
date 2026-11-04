import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { IdleBackoff } from '../bridge/idleBackoff';
import type { HostClient, HostReady } from '../bridge/client';
import { composerPermissionTier } from '../bridge/permissionTierProjection';
import type { PermissionTier, ResolvedPermissionTier } from '../bridge/permissionTierProjection';
import { observeDisplayDefaults } from './displayDefaults';

interface ComposerRuntimeSettings {
  readonly sendHoldMS: number;
  readonly permissionTier: ResolvedPermissionTier | null;
  readonly defaultPermissionTier: PermissionTier | null;
  readonly conversationId: string | null;
}

interface PublishedTier {
  readonly conversationId: string | null;
  readonly tier: ResolvedPermissionTier['tier'] | null;
  readonly revision: number | null;
}

// The host configuration is the authority. A failed refresh retains send-hold
// timing, while the permission chip becomes unavailable instead of going stale.
export function useComposerSendHold(client: HostClient, ready: HostReady | null, conversationId: string | null): {
  readonly sendHoldMS: number;
  readonly permissionTier: ResolvedPermissionTier | null;
  readonly defaultPermissionTier: PermissionTier | null;
} {
  const [settings, setSettings] = useState<ComposerRuntimeSettings>({ sendHoldMS: 1500, permissionTier: null, defaultPermissionTier: null, conversationId: null });
  const lastPublished = useRef<PublishedTier>({ conversationId: null, tier: null, revision: null });
  const identity = ready === null ? null : 'host';
  const revision = ready?.config_revision;

  useLayoutEffect(() => {
    if (settings.conversationId === conversationId && (identity !== null || settings.permissionTier === null)) return;
    const previousTier = settings.permissionTier?.tier ?? null;
    const previousRevision = settings.permissionTier?.config_revision
      ?? (lastPublished.current.conversationId === settings.conversationId ? lastPublished.current.revision : null);
    setSettings((current) => ({ ...current, permissionTier: null, defaultPermissionTier: null, conversationId }));
    if (conversationId !== null && previousTier !== null) {
      void client.uiEvent({ level: 'info', event: 'composer.permission_tier.published', surface: 'chat',
        conversation_id: conversationId, cause: identity === null ? 'host_unavailable' : 'conversation_changed',
        fields: { decision: 'publish', from: previousTier, to: 'unavailable', config_revision: previousRevision } }).catch(() => undefined);
    }
    lastPublished.current = { conversationId, tier: null, revision: previousRevision };
  }, [client, conversationId, identity, settings.conversationId, settings.permissionTier]);

  useEffect(() => {
    if (identity === null) return;
    const targetConversation = conversationId; const idle = new IdleBackoff(15_000, 120_000);
    let disposed = false, reading = false, refreshPending = false, failures = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const publishTier = (tier: ResolvedPermissionTier | null, configRevision: number | null, cause: string) => {
      if (disposed) return;
      const previous = lastPublished.current.conversationId === targetConversation
        ? lastPublished.current : { conversationId: targetConversation, tier: null, revision: null };
      const nextTier = tier?.tier ?? null;
      const publishedRevision = configRevision ?? previous.revision;
      lastPublished.current = { conversationId: targetConversation, tier: nextTier, revision: publishedRevision };
      setSettings((current) => ({ ...current, permissionTier: tier, conversationId: targetConversation }));
      if (targetConversation !== null && previous.tier !== nextTier) {
        void client.uiEvent({ level: 'info', event: 'composer.permission_tier.published', surface: 'chat',
          conversation_id: targetConversation, cause, fields: { decision: 'publish',
            from: previous.tier ?? 'unavailable', to: nextTier ?? 'unavailable', config_revision: publishedRevision } }).catch(() => undefined);
      }
    };
    const read = async () => {
      if (disposed) return;
      if (reading) { refreshPending = true; return; }
      clearTimeout(timer);
      if (document.visibilityState === 'hidden') {
        timer = setTimeout(() => { void read(); }, 30_000);
        return;
      }
      reading = true;
      try {
        const config = await client.readConfig(targetConversation ?? undefined);
        if (disposed) return;
        setSettings((current) => ({ ...current, sendHoldMS: config.composer?.send_hold_ms ?? 1500,
          defaultPermissionTier: config.general.default_permission_tier }));
        observeDisplayDefaults(config);
        const permissionTier = composerPermissionTier(config);
        publishTier(permissionTier, config.revision, permissionTier === null ? 'permission_tier_unavailable' : 'config_read');
        failures = 0; idle.observe(config.revision);
      } catch {
        failures += 1;
        const priorRevision = lastPublished.current.conversationId === targetConversation ? lastPublished.current.revision : null;
        publishTier(null, priorRevision, 'config_read_failed');
      } finally {
        reading = false;
        if (!disposed && refreshPending) { refreshPending = false; void read(); }
        else if (!disposed) timer = setTimeout(() => { void read(); }, failures > 0 ? Math.min(60_000, 15_000 * 2 ** Math.min(failures, 2)) : idle.delayMs());
      }
    };
    const refresh = () => { void read(); };
    void read();
    window.addEventListener('gormlin.config.changed', refresh);
    window.addEventListener('focus', refresh);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      disposed = true;
      clearTimeout(timer);
      window.removeEventListener('gormlin.config.changed', refresh);
      window.removeEventListener('focus', refresh);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, [client, identity, revision, conversationId]);
  return { sendHoldMS: settings.sendHoldMS,
    permissionTier: settings.conversationId === conversationId ? settings.permissionTier : null,
    defaultPermissionTier: settings.conversationId === conversationId ? settings.defaultPermissionTier : null };
}
