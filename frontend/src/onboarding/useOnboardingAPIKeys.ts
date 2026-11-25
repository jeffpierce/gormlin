import { useCallback, useEffect, useRef, useState } from 'react';
import type { UIEventInput } from '../bridge/uiEventClient';
import type { APIKeyConnectReply, APIKeyConnectCommand, APIKeyProvider } from '../bridge/generated/providers.gen';
import { connectionCancelLine, type ProviderConnectionCancelReply } from '../bridge/providerConnectionCancel';
export type APIKeyMetadata = Omit<APIKeyConnectCommand, 'secret'>;
export type APIKeyStatus = 'idle' | 'connecting' | 'connected' | 'interrupted' | 'failed';
export type APIKeyConnector = (request: APIKeyConnectCommand) => Promise<APIKeyConnectReply>;
type CancelConnection = (commandID: string) => Promise<ProviderConnectionCancelReply>;
type KeyRecord = {
    request: APIKeyMetadata;
    status: APIKeyStatus;
    reply?: APIKeyConnectReply;
    error?: string;
};
type Records = Partial<Record<APIKeyProvider, KeyRecord>>;
const messageOf = (error: unknown) => error instanceof Error ? error.message : 'Provider connection was not confirmed.';
const unknownOutcome = (value: unknown) => {
    const error = value && typeof value === 'object' ? value as Record<string, unknown> : {};
    const nested = error.underlying_cause && typeof error.underlying_cause === 'object' ? error.underlying_cause as Record<string, unknown> : {};
    if (typeof nested.type === 'string' && /commit_pending|unconfirmed|readback_unavailable|reconcile/.test(nested.type))
        return true;
    return !(typeof error.code === 'string' && error.code.startsWith('ERR-')
        && !['ERR-HOST-STARTING', 'ERR-ROUTE-UNAVAILABLE'].includes(error.code));
};
/**
 * Exact Connect intent and pasted secret live only in this mounted setup session. One attempt per press: a connect whose reply
 * never arrived is a failure with its cause (the cause also goes to the log as provider.key_connect_unconfirmed), and
 * pressing Connect again resends the same command id, which the host applies at most once. Nothing is retried automatically.
 */
export function useOnboardingAPIKeys(connect: APIKeyConnector | undefined, freshSetup = false, cancelConnection?: CancelConnection,
    report?: (event: UIEventInput) => Promise<unknown>) {
    const [values, setValues] = useState<Partial<Record<APIKeyProvider, string>>>({});
    const [records, setRecords] = useState<Records>({});
    const valuesRef = useRef(values), recordsRef = useRef(records), generation = useRef(0);
    const inFlight = useRef(new Set<APIKeyProvider>()), cancelled = useRef(new Set<APIKeyProvider>());
    const publish = useCallback((next: Records) => {
        recordsRef.current = next;
        setRecords(next);
    }, []);
    useEffect(() => {
        generation.current++;
        valuesRef.current = {};
        setValues({});
        publish({});
        inFlight.current.clear();
        cancelled.current.clear();
        return () => {
            generation.current++;
            for (const provider of inFlight.current) {
                const id = recordsRef.current[provider]?.request.command_id;
                if (id)
                    void cancelConnection?.(id).catch(() => undefined);
            }
            valuesRef.current = {};
            recordsRef.current = {};
        };
    }, [freshSetup, cancelConnection, publish]);
    const setValue = useCallback((provider: APIKeyProvider, value: string) => {
        if (inFlight.current.has(provider))
            return;
        if (valuesRef.current[provider] !== value) {
            const next = {
                ...recordsRef.current
            };
            delete next[provider];
            publish(next);
        }
        valuesRef.current = {
            ...valuesRef.current, [provider]: value
        };
        setValues(valuesRef.current);
    }, [publish]);
    const connectKey = useCallback(async (provider: APIKeyProvider, metadata: APIKeyMetadata) => {
        const secret = valuesRef.current[provider];
        if (!connect || !secret || inFlight.current.has(provider))
            throw new Error('Enter a key before connecting this account.');
        const epoch = generation.current, request = recordsRef.current[provider]?.request ?? metadata;
        cancelled.current.delete(provider);
        inFlight.current.add(provider);
        try {
            if (generation.current === epoch && !cancelled.current.has(provider)) {
                publish({
                    ...recordsRef.current, [provider]: {
                        request, status: 'connecting'
                    }
                });
                try {
                    const reply = await connect({
                        ...request, secret
                    });
                    if (generation.current !== epoch)
                        throw new Error('Connection observation ended.');
                    if (reply.status === 'failed') {
                        publish({
                            ...recordsRef.current, [provider]: {
                                request, reply, status: 'failed', error: reply.cause
                            }
                        });
                        throw Object.assign(new Error(reply.cause ?? 'Provider rejected this key.'), {
                            code: 'ERR-CREDENTIAL-REJECTED'
                        });
                    }
                    publish({
                        ...recordsRef.current, [provider]: {
                            request, reply, status: 'connected'
                        }
                    });
                    valuesRef.current = {
                        ...valuesRef.current, [provider]: ''
                    };
                    setValues(valuesRef.current);
                    return reply;
                }
                catch (cause) {
                    if (generation.current !== epoch)
                        throw cause;
                    if (cancelled.current.has(provider) || !unknownOutcome(cause)) {
                        publish({
                            ...recordsRef.current, [provider]: {
                                request,
                                status: cancelled.current.has(provider) ? 'interrupted' : 'failed', error: messageOf(cause)
                            }
                        });
                        throw cause;
                    }
                    publish({
                        ...recordsRef.current, [provider]: {
                            request, status: 'failed',
                            error: `${messageOf(cause)} Press Connect to try again.`
                        }
                    });
                    void report?.({ level: 'warn', event: 'provider.key_connect_unconfirmed', surface: 'admin', cause: messageOf(cause).slice(0, 200),
                        fields: { provider, command_id: request.command_id } }).catch(() => undefined);
                    throw cause;
                }
            }
            throw Object.assign(new Error('Cancellation requested. Connect again to retry the same request.'), {
                code: 'ERR-CANCELLED'
            });
        }
        finally {
            inFlight.current.delete(provider);
        }
    }, [connect, publish, report]);
    const cancelKey = useCallback(async (provider: APIKeyProvider) => {
        const record = recordsRef.current[provider], epoch = generation.current;
        if (!record || !cancelConnection)
            throw new Error('There is no connection command to cancel.');
        cancelled.current.add(provider);
        const reply = await cancelConnection(record.request.command_id);
        if (generation.current === epoch) {
            const current = recordsRef.current[provider] ?? record;
            publish({
                ...recordsRef.current, [provider]: {
                    ...current, error: connectionCancelLine(reply)
                }
            });
        }
        return reply;
    }, [cancelConnection, publish]);
    return {
        value: (provider: APIKeyProvider) => values[provider] ?? '', setValue,
        status: (provider: APIKeyProvider) => records[provider]?.status ?? 'idle',
        reply: (provider: APIKeyProvider) => records[provider]?.reply,
        request: (provider: APIKeyProvider) => records[provider]?.request,
        error: (provider: APIKeyProvider) => records[provider]?.error, connect: connectKey, cancel: cancelKey
    };
}
export type OnboardingAPIKeyController = ReturnType<typeof useOnboardingAPIKeys>;
