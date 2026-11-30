import { useState } from 'react';
import type { CompanionBuildJob } from '../lib/api';
import { recordedBuildModel } from '../lib/agent-model-selection';
import { buildStateLabel, projectBuildHistory } from '../lib/project-build-history';
import { companionJobIsTerminal } from '../lib/refine-run-connection';
import type { OpenCodeProjectHistoryEntry } from '../types/opencode';

interface Props<T extends OpenCodeProjectHistoryEntry> {
  jobs: CompanionBuildJob[];
  stale: boolean;
  archive: T[];
  busy: boolean;
  loading: boolean;
  error: string | null;
  onRetry: () => void;
  onRestore: (entry: T) => void;
  onView: (job: CompanionBuildJob) => void;
}

export function ProjectBuildHistory<T extends OpenCodeProjectHistoryEntry>({ jobs, stale, archive, busy, loading, error, onRetry, onRestore, onView }: Props<T>) {
  const [limit, setLimit] = useState(5);
  const rows = projectBuildHistory(jobs, archive);

  return <section className="card build-history-card" id="project-build-history" tabIndex={-1} aria-label="Build history">
    <h2>Build history</h2>
    {error && <p className="error-inline">{error} <button className="button secondary tiny" type="button" onClick={onRetry}>Retry</button></p>}
    {rows.length === 0 && !error && <p className="meta">{loading ? 'Loading builds…' : 'Your builds will appear here.'}</p>}
    <div className="run-history-list">
      {rows.slice(0, limit).map(({ id, timestamp, job, entry }) => {
        const archivedStatus = entry?.status;
        const status = stale && archivedStatus && companionJobIsTerminal({ status: archivedStatus }) ? archivedStatus : job?.status || archivedStatus;
        const live = job && status && !companionJobIsTerminal({ status });
        const updates = job?.liveStatuses?.length ? job.liveStatuses : job?.buildStatus ? [job.buildStatus] : [];
        const attachments = entry?.attachments?.length ? entry.attachments.map(file => file.name) : job?.attachments?.map(file => file.filename) || job?.submittedFiles || [];
        const prompt = entry?.request ?? job?.instructions ?? entry?.instructions ?? '';
        const source = job?.source === 'phone' ? 'Phone' : '';
        const model = recordedBuildModel(job?.model || entry?.model, job?.agentDriver);
        const summary = job?.error || entry?.outputSummary || job?.resultText;
        const date = new Date(timestamp);
        return <details className="build-history-row" key={id}>
          <summary>
            <span className="build-history-copy">
              <strong>{prompt || attachments.join(', ') || 'Build'}</strong>
              <span className="meta">{[Number.isFinite(date.getTime()) ? date.toLocaleString() : '', source, model].filter(Boolean).join(' · ')}</span>
            </span>
            <span className={`run-status status-${status === 'canceled' ? 'cancelled' : status}`}>{stale && live ? 'Updates paused' : buildStateLabel(status)}</span>
          </summary>
          <div className="build-history-details">
            {prompt && <p className="build-submitted-prompt">{prompt}</p>}
            {attachments.length > 0 && <div className="run-history-item-attachments" aria-label="Submitted files">{attachments.map((file, index) => <span className="history-attachment-chip" key={index}>{file}</span>)}</div>}
            {(entry?.missingAttachmentCount || 0) > 0 && <p className="meta">{entry?.missingAttachmentCount} archived files unavailable</p>}
            {updates.length > 0 && <div><strong>Progress</strong><ol className="build-progress-list">
              {updates.map((update, index) => <li key={index}>{update.text}</li>)}
            </ol></div>}
            {summary && <p className="meta build-submitted-prompt">{summary}</p>}
            {live && <button className="button secondary tiny" type="button" onClick={() => onView(job)}>View activity</button>}
            {entry && !live && <button className="button secondary tiny" type="button" disabled={busy} onClick={() => onRestore({ ...entry, instructions: prompt })}>Restore prompt and files</button>}
          </div>
        </details>;
      })}
    </div>
    {rows.length > limit && <button className="button secondary" type="button" onClick={() => setLimit(value => value + 5)}>Load more builds</button>}
  </section>;
}
