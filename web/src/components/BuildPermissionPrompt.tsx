import { agentPermissionResponses, permissionResponseLabels } from '../lib/agent-permissions';
import type { OpenCodePermission, OpenCodePermissionRespondRequest } from '../types/opencode';

export function BuildPermissionPrompt({ id, permission, busy, onRespond }: {
  id?: string;
  permission: OpenCodePermission;
  busy: boolean;
  onRespond: (response: OpenCodePermissionRespondRequest['response']) => void;
}) {
  const responses = agentPermissionResponses(permission);
  const prefix = responses.includes('execpolicy') && permission.execPolicyAmendment;
  return (
    <div className="input-panel permission-prompt" id={id} tabIndex={-1} role="group" aria-label="Permission requested">
      <h3>Permission requested</h3>
      <p>{permission.title}</p>
      {permission.message && <p className="meta-text">{permission.message}</p>}
      {permission.pattern && <p className="meta-text"><code>{permission.pattern}</code></p>}
      {prefix && (
        <p className="meta-text">If you always allow this prefix, Codex can run future commands that start with{' '}
          <code>{prefix.map(part => /^[A-Za-z0-9_./:@%+=,-]+$/.test(part) ? part : JSON.stringify(part)).join(' ')}</code> without asking again.
        </p>
      )}
      {responses.includes('build') && permission.buildApprovalTool && <p className="meta-text">Allow for this build applies to {permission.buildApprovalTool} until the build ends.</p>}
      {responses.includes('all') && <p className="meta-text"><strong>Allow all for this build</strong> lets the agent run commands and change files without asking again until this build ends.</p>}
      <div className="row">
        {responses.map(response => (
          <button key={response} type="button"
            className={response === 'once' ? 'button' : response === 'reject' || response === 'cancel' ? 'button danger' : 'button secondary'}
            disabled={busy} onClick={() => onRespond(response)}>
            {permissionResponseLabels[response]}
          </button>
        ))}
      </div>
    </div>
  );
}
