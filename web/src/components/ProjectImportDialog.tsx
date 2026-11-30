import { useEffect, useRef, useState } from 'react';
import { ApiError, openCodeApi, toErrorMessage } from '../lib/api';
import { saveProjectArchive, type ImportedProject, type ProjectArchive } from '../lib/project-import';
import './project-import.css';

interface Props {
  archive: ProjectArchive;
  blocked: boolean;
  onClose(): void;
  onOpen(project: ImportedProject): Promise<boolean>;
}

export function ProjectImportDialog({ archive: { file, inspection }, blocked, onClose, onOpen }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const mounted = useRef(false);
  const pending = useRef(false);
  const requestId = useRef('');
  const latest = useRef({ blocked, onOpen, onClose });
  latest.current = { blocked, onOpen, onClose };
  const [name, setName] = useState(inspection.name);
  const [parent, setParent] = useState(inspection.defaultParent);
  const [busy, setBusy] = useState<'saving' | 'opening' | 'choosing' | null>(null);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(false);
  const [saved, setSaved] = useState<ImportedProject | null>(null);
  const locked = !!busy || retry;

  useEffect(() => {
    const element = dialog.current;
    const opener = document.activeElement;
    mounted.current = true;
    element?.showModal();
    return () => {
      mounted.current = false;
      element?.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);

  async function chooseFolder() {
    if (pending.current) return;
    pending.current = true;
    setBusy('choosing');
    setError('');
    try {
      const result = await openCodeApi.pickProjectFolder(parent.trim() || undefined, 'save');
      if (!mounted.current || result.canceled) return;
      if (!result.success || !result.path) throw new Error();
      setParent(result.path);
    } catch {
      if (mounted.current) setError('Could not open the folder chooser. Enter the path to an existing folder.');
    } finally {
      pending.current = false;
      if (mounted.current) setBusy(null);
    }
  }

  async function openProject(project: ImportedProject) {
    if (latest.current.blocked) return;
    setBusy('opening');
    if (await latest.current.onOpen(project)) {
      if (mounted.current) latest.current.onClose();
    } else {
      throw new Error('Could not open this project. Check the folder and try again.');
    }
  }

  async function submit(existing?: ImportedProject) {
    if (pending.current || blocked) return;
    pending.current = true;
    setError('');
    try {
      const selected = existing ?? saved;
      if (selected) {
        await openProject(selected);
        return;
      }
      setBusy('saving');
      requestId.current ||= crypto.randomUUID();
      let result: ImportedProject;
      try {
        result = await saveProjectArchive(file, name.trim(), parent.trim(), requestId.current);
      } catch (cause) {
        if (cause instanceof ApiError && cause.status >= 400 && cause.status < 500 && cause.status !== 408) requestId.current = '';
        if (mounted.current) setRetry(!!requestId.current);
        throw cause;
      }
      if (!mounted.current) return;
      setSaved(result);
      setRetry(false);
      await openProject(result);
    } catch (cause) {
      if (mounted.current) setError(toErrorMessage(cause, 'Could not confirm the import. Try again.'));
    } finally {
      pending.current = false;
      if (mounted.current) setBusy(null);
    }
  }

  return <dialog className="oss-import-dialog" ref={dialog} aria-labelledby="oss-import-title"
    onCancel={event => { event.preventDefault(); onClose(); }}>
    <form onSubmit={event => { event.preventDefault(); void submit(); }}>
      <header>
        <h2 id="oss-import-title">{saved ? 'Project imported' : 'Import project'}</h2>
        <p className="meta">{saved ? saved.path : file.name}</p>
      </header>
      {!saved && <>
        <label><span className="field-label">Project name</span>
          <input className="input" value={name} required maxLength={100} disabled={locked}
            onChange={event => { setName(event.target.value); setError(''); }} />
        </label>
        <div>
          <label className="field-label" htmlFor="oss-import-folder">Save in</label>
          <div className="oss-import-folder">
            <input className="input" id="oss-import-folder" value={parent} title={parent} required disabled={locked}
              onChange={event => { setParent(event.target.value); setError(''); }} />
            <button className="button secondary" type="button" disabled={locked} onClick={() => void chooseFolder()}>Choose folder</button>
          </div>
          <p className="meta">Glowbom creates a new project folder here.</p>
        </div>
        {inspection.existing && <section className="oss-import-existing">
          <strong>Previously imported</strong><p className="meta">{inspection.existing.path}</p>
          <button className="button secondary" type="button" disabled={locked || blocked} onClick={() => void submit(inspection.existing)}>Open existing project</button>
        </section>}
        {inspection.warnings?.map(warning => <p className="meta" key={warning}>{warning}</p>)}
      </>}
      {error && <p className="error-inline" role="alert">{error}</p>}
      <p className="meta oss-import-status" role="status">{busy === 'saving' ? 'Saving the project. If you close this window, look for it in Project.' : busy === 'opening' ? 'Opening project…' : busy === 'choosing' ? 'Choosing a folder…' : blocked ? 'Wait for the current build to finish before opening a project.' : retry ? 'The project may already be saved. Retry to check the same import.' : ''}</p>
      <footer>
        <button className="button secondary" type="button" onClick={onClose}>{busy === 'saving' || saved || retry ? 'Close' : 'Cancel'}</button>
        <button className="button" type="submit" disabled={!!busy || blocked || (!saved && (!name.trim() || !parent.trim()))}>
          {saved ? 'Open project' : retry ? 'Retry import' : inspection.existing ? 'Import a copy' : 'Import and open'}
        </button>
      </footer>
    </form>
  </dialog>;
}
