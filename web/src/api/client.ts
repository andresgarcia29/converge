import { Code, ConnectError, createPromiseClient } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import type { Timestamp } from '@bufbuild/protobuf';
import { ConvergeService } from '../gen/converge/v1/service_connect.js';

const baseUrl = typeof window !== 'undefined' && window.location?.origin ? window.location.origin : 'http://127.0.0.1:5273';

export const transport = createConnectTransport({
  baseUrl,
  useBinaryFormat: false,
  fetch: (input, init) =>
    globalThis.fetch(input, {
      ...init,
      credentials: 'same-origin',
    }),
});

export const convergeClient = createPromiseClient(ConvergeService, transport);

export interface ParsedStudioError {
  message: string;
  code: string;
  confirmationUrl?: string;
  requiresInteractiveHuman: boolean;
  requiresFreshAuth: boolean;
}

export function parseStudioError(err: unknown): ParsedStudioError {
  if (err instanceof ConnectError) {
    const raw = err.rawMessage || err.message;
    const confirmMatch = /\(confirm at:\s*([^)]+)\)/i.exec(raw);
    const requiresInteractiveHuman = raw.includes('HUMAN_CONFIRMATION_REQUIRED');
    const requiresFreshAuth = raw.includes('FRESH_AUTH_REQUIRED');
    return {
      message: raw,
      code: Code[err.code] ?? String(err.code),
      confirmationUrl: confirmMatch?.[1]?.trim(),
      requiresInteractiveHuman,
      requiresFreshAuth,
    };
  }
  if (err instanceof Error) {
    return {
      message: err.message,
      code: 'UNKNOWN',
      requiresInteractiveHuman: err.message.includes('HUMAN_CONFIRMATION_REQUIRED'),
      requiresFreshAuth: err.message.includes('FRESH_AUTH_REQUIRED'),
    };
  }
  return {
    message: String(err),
    code: 'UNKNOWN',
    requiresInteractiveHuman: false,
    requiresFreshAuth: false,
  };
}

export function formatTimestamp(ts?: Timestamp): string {
  if (!ts) {
    return '—';
  }
  const ms = Number(ts.seconds) * 1000 + Math.floor(ts.nanos / 1_000_000);
  if (!Number.isFinite(ms) || ms <= 0) {
    return '—';
  }
  return new Date(ms).toISOString().replace('T', ' ').slice(0, 19) + 'Z';
}

export function isSafeHttpUrl(raw: string): boolean {
  try {
    const u = new URL(raw);
    return u.protocol === 'https:' || u.protocol === 'http:';
  } catch {
    return false;
  }
}

export function bytesToBase64(bytes: Uint8Array): string {
  let binary = '';
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    const slice = bytes.subarray(i, Math.min(i + chunk, bytes.length));
    binary += String.fromCharCode(...slice);
  }
  return btoa(binary);
}
