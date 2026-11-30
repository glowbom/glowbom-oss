import type { OpenCodePermission, OpenCodePermissionRespondRequest } from '../types/opencode';

type PermissionResponse = OpenCodePermissionRespondRequest['response'];

export function readCommandPrefix(raw: unknown): string[] | undefined {
  if (!Array.isArray(raw) || raw.length === 0 || raw.length > 32) return undefined;
  let bytes = 0;
  const encoder = new TextEncoder();
  for (const part of raw) {
    // A remembered rule needs a prefix the user can review in full.
    if (typeof part !== 'string' || !part || /[\p{Cc}\p{Cf}\u2028\u2029]/u.test(part) || part.includes('[redacted]')) return undefined;
    const length = encoder.encode(part).length;
    if (length > 512) return undefined;
    bytes += length;
  }
  return bytes <= 2000 ? raw : undefined;
}

export function normalizePermissionResponses(raw: unknown, sessionID = '', permissionID = '', prefix?: string[]): OpenCodePermission['availableResponses'] {
  if (raw === undefined) return undefined;
  if (!Array.isArray(raw)) return [];
  const nativeRememberScope = sessionID.startsWith('codex:') || sessionID.startsWith('acp:') || permissionID.startsWith('codex-') || permissionID.startsWith('acp-');
  return [...new Set(raw.filter((value): value is PermissionResponse => {
    switch (value) {
      case 'once': case 'reject': case 'cancel': case 'session': return true;
      case 'always': return !nativeRememberScope;
      case 'all': return raw.includes('once');
      case 'build': return sessionID.startsWith('acp:');
      case 'execpolicy': return sessionID.startsWith('codex:') && !!prefix;
      default: return false;
    }
  }))];
}

export function agentPermissionResponses(permission: OpenCodePermission): PermissionResponse[] {
  const available = normalizePermissionResponses(permission.availableResponses, permission.sessionID, permission.id, readCommandPrefix(permission.execPolicyAmendment));
  if (available) return available;
  if (/^(codex|acp):/.test(permission.sessionID) || /^(codex|acp)-/.test(permission.id)) return ['once', 'reject'];
  return ['once', 'always', 'reject'];
}

export const permissionResponseLabels: Record<PermissionResponse, string> = {
  once: 'Allow once',
  always: 'Always allow',
  session: 'Allow for this session',
  build: 'Allow for this build',
  all: 'Allow all for this build',
  execpolicy: 'Always allow this command prefix',
  reject: 'Do not allow',
  cancel: 'Cancel build',
};

export const allBuildPermissionScope = 'Automatically approves tool requests until this build ends. The agent can run commands and change files using your access to this computer.';
export const cursorPermissionScope = 'Cursor already runs tool requests automatically, subject to its local CLI deny rules.';
