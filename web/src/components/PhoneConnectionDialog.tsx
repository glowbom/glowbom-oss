import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ApiError, companionApi, type CompanionNearbyPairingRequest, type CompanionStatus } from '../lib/api';
import './phone-connection-dialog.css';

type Props = {
  project: { path: string; name: string } | null;
  model: string;
  modelLabel: string;
  onSharedWithoutModel(path: string): void;
  onChooseProject(): void;
  onClose(): void;
};

type Operation = 'check' | 'share' | 'stop' | 'discover' | 'approve' | 'reject';

const failureMessages: Record<Operation, string> = {
  check: 'Could not check phone access. Make sure Glowbom OSS is running, then try again.',
  share: 'Could not share this project. Check that its folder is available and this computer is on Wi-Fi or Ethernet.',
  stop: 'Could not confirm that phone access stopped. Check the connection again.',
  discover: 'Could not open nearby pairing. Check your network and try again.',
  approve: 'Could not confirm the approval. Check the connection and compare the current codes.',
  reject: 'Could not confirm the rejection. Check the connection again.',
};

function connectionError(operation: Operation, cause: unknown) {
  if (!(cause instanceof ApiError)) return failureMessages[operation];
  const oldEnable = operation === 'share' && cause.status === 400 && cause.message.trim() === 'Invalid companion request.';
  if (cause.status === 404 || oldEnable) {
    return 'Restart Glowbom OSS from the updated source, then try again to share a single project.';
  }
  if (operation === 'share' && cause.status === 409) {
    return 'A phone connection is already active. Check the connection before sharing another project.';
  }
  if (operation === 'share' && cause.message.startsWith('Could not share the selected build model')) {
    return 'Could not use the selected model. Choose a connected model beside Build, then try again.';
  }
  return failureMessages[operation];
}

function validRequest(request: CompanionNearbyPairingRequest) {
  return /^\d{6}$/.test(request.code) && Date.parse(request.expiresAt) > Date.now();
}

export function PhoneConnectionDialog({ project, model, modelLabel, onSharedWithoutModel, onChooseProject, onClose }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useId();
  const [status, setStatus] = useState<CompanionStatus | null>(null);
  const [network, setNetwork] = useState('');
  const [busy, setBusy] = useState<Operation | null>('check');
  const [error, setError] = useState('');
  const [feedback, setFeedback] = useState('');
  const request = useRef<{ operation: Operation; controller: AbortController } | null>(null);

  const run = useCallback(async (
    operation: Operation,
    send: (signal: AbortSignal) => Promise<CompanionStatus>,
    success = '',
    background = false,
  ) => {
    if (request.current) {
      if (operation === 'check' || request.current.operation !== 'check') return;
      request.current.controller.abort();
    }
    const controller = new AbortController();
    request.current = { operation, controller };
    if (!background) {
      setBusy(operation);
      setError('');
      setFeedback('');
    }
    const timeout = window.setTimeout(() => controller.abort(), operation === 'share' ? 45000 : 15000);
    try {
      const result = await send(controller.signal);
      if (request.current?.controller !== controller) return;
      setStatus(result);
      setNetwork(current => result.interfaces.some(item => item.address === current) ? current : result.interfaces[0]?.address || '');
      setError('');
      if (success || !result.active) setFeedback(success);
    } catch (cause) {
      if (request.current?.controller !== controller) return;
      setError(connectionError(operation, cause));
      // The server may have accepted a change even if its response was lost.
      setStatus(null);
      setFeedback('');
    } finally {
      window.clearTimeout(timeout);
      if (request.current?.controller === controller) {
        request.current = null;
        setBusy(null);
      }
    }
  }, []);

  const refresh = useCallback((background = false) => {
    void run('check', signal => companionApi.getStatus(signal), '', background);
  }, [run]);

  useEffect(() => {
    const element = dialog.current;
    const opener = document.activeElement;
    element?.showModal();
    refresh();
    const checkWhenVisible = () => { if (!document.hidden) refresh(true); };
    window.addEventListener('focus', checkWhenVisible);
    document.addEventListener('visibilitychange', checkWhenVisible);
    return () => {
      request.current?.controller.abort();
      request.current = null;
      window.removeEventListener('focus', checkWhenVisible);
      document.removeEventListener('visibilitychange', checkWhenVisible);
      element?.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, [refresh]);

  useEffect(() => {
    if (!status?.active) return;
    const timer = window.setInterval(() => { if (!document.hidden) refresh(true); }, 2500);
    return () => window.clearInterval(timer);
  }, [status?.active, refresh]);

  const shared = status?.scope === 'current-project' ? status.sharedProject : undefined;
  const nearby = status?.discovery;
  const expires = status?.pairing && new Date(status.pairing.expiresAt);
  const requests = status?.pairingRequests ?? [];

  function respond(pending: CompanionNearbyPairingRequest, decision: 'approve' | 'reject') {
    if (!validRequest(pending)) { refresh(); return; }
    void run(decision, signal => companionApi.respondToNearbyPairing({
      id: pending.id, code: pending.code, decision,
    }, signal), decision === 'approve' ? 'Approved. Finish connecting on your phone.' : 'Phone request rejected.');
  }

  return createPortal(
    <dialog ref={dialog} className="oss-phone-dialog" aria-labelledby={title}
      onCancel={event => { event.preventDefault(); onClose(); }}>
      <header>
        <h2 id={title}>Connect phone</h2>
        <button className="oss-phone-close" type="button" aria-label="Close phone connection" onClick={onClose}>
          <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round"><path d="m6 6 12 12m0-12L6 18" /></svg>
        </button>
      </header>
      <div className="oss-phone-body">
        {status && !status.active && status.supportsCurrentProject !== true && <>
          <p>Restart Glowbom OSS from the updated source to share a single project with your phone.</p>
          <button type="button" disabled={!!busy} onClick={() => refresh()}>Check again</button>
        </>}
        {status && !status.active && status.supportsCurrentProject === true && (project ? <>
          <p>Share <strong>{project.name}</strong> with your phone on the same Wi-Fi. An approved phone can read the project, choose a coding agent, start builds, and approve changes.</p>
          {model ? <p>On Android, <strong>Desktop default</strong> uses {modelLabel}.</p>
            : <p>Choose a model beside Build or tap <strong>Choose agent</strong> on your phone before starting a build.</p>}
          {status.interfaces.length > 1 && <label>Network on this computer
            <select value={network} onChange={event => setNetwork(event.target.value)} disabled={!!busy}>
              {status.interfaces.map(item => <option key={item.address} value={item.address}>{item.name} ({item.address})</option>)}
            </select>
          </label>}
          {network ? <button className="oss-phone-primary" type="button" disabled={!!busy}
            onClick={() => void run('share', signal => companionApi.enable({
              scope: 'current-project', address: network, projectPaths: [project.path], ...(model ? { model } : {}),
            }, signal).then(result => {
              if (!signal.aborted && !model && result.active) onSharedWithoutModel(project.path);
              return result;
            }))}>{busy === 'share' ? 'Starting…' : 'Share project'}</button> : <>
            <p>Connect this computer to Wi-Fi or Ethernet, then check again.</p>
            <button type="button" disabled={!!busy} onClick={() => refresh()}>Check again</button>
          </>}
        </> : <>
          <p>Choose the project you want to control from your phone.</p>
          <button className="oss-phone-primary" type="button" onClick={onChooseProject}>Choose project</button>
        </>)}
        {status?.active && <>
          {shared ? <div className="oss-phone-project">
            <strong>Sharing {shared.name}</strong>
            {expires && Number.isFinite(expires.getTime()) && <span>Phone access expires <time dateTime={expires.toISOString()}>{expires.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' })}</time>.</span>}
          </div> : <p>A phone connection is already sharing projects on this computer. Stop it before sharing a single project.</p>}
          {shared && project && shared.path !== project.path &&
            <p>To share <strong>{project.name}</strong>, stop sharing <strong>{shared.name}</strong> first.</p>}
          {shared && <>
            {nearby?.active ? <p>On the same Wi-Fi, open Glowbom on your phone and tap <strong>Find Desktop</strong>. Compare the six-digit code on both screens.</p> : <>
              <p>{nearby?.message ? 'Nearby discovery is unavailable. Check that both devices are on the same Wi-Fi, then try again.' : 'Open nearby pairing to connect a phone on the same Wi-Fi.'}</p>
              <button className="oss-phone-primary" type="button" disabled={!!busy}
                onClick={() => void run('discover', signal => companionApi.setNearbyPairing(true, signal))}>
                {busy === 'discover' ? 'Opening…' : 'Open nearby pairing'}
              </button>
            </>}
            <div className="oss-phone-requests" aria-live="polite">
              {requests.map(item => <section className="oss-phone-request" key={item.id}>
                <strong>{item.deviceName || 'A nearby phone'} wants to connect</strong>
                {validRequest(item) ? <>
                  <span className="oss-phone-code" aria-label={`Matching code ${item.code.split('').join(' ')}`}>{item.code}</span>
                  <p>Approve only if this code matches the one on your phone.</p>
                  <div className="oss-phone-actions">
                    <button className="oss-phone-primary" type="button" disabled={!!busy} onClick={() => respond(item, 'approve')}>Codes match, approve</button>
                    <button type="button" disabled={!!busy} onClick={() => respond(item, 'reject')}>Reject</button>
                  </div>
                </> : <p>This request expired. Use Find Desktop on your phone to try again.</p>}
              </section>)}
            </div>
          </>}
          <button type="button" disabled={!!busy} onClick={() => void run('stop', signal => companionApi.disable(signal), 'Phone access stopped.')}>
            {busy === 'stop' ? 'Stopping…' : 'Stop sharing'}
          </button>
        </>}
        {error && <>
          <p role="alert">{error}</p>
          <button type="button" disabled={!!busy} onClick={() => refresh()}>Check again</button>
        </>}
        <p role="status">{busy === 'check' ? 'Checking phone access…'
          : busy === 'approve' ? 'Approving this phone…'
          : busy === 'reject' ? 'Rejecting this request…' : feedback}</p>
      </div>
    </dialog>, document.body,
  );
}
