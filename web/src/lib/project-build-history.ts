import type { CompanionBuildJob } from './api';
import { canonicalProjectPath } from './chat';
import { companionJobIsTerminal } from './refine-run-connection';
import type { OpenCodeProjectHistoryEntry } from '../types/opencode';

export function projectBuildHistory<T extends OpenCodeProjectHistoryEntry>(jobs: CompanionBuildJob[], archive: T[]) {
  const byRun = new Map(archive.filter(entry => entry.runId).map(entry => [entry.runId!, entry]));
  const matched = new Set<T>();
  type Row = { id: string; timestamp: string; job?: CompanionBuildJob; entry?: T };
  const rows: Row[] = jobs.map(job => {
    const entry = job.runId ? byRun.get(job.runId) : undefined;
    if (entry) matched.add(entry);
    return { id: job.id, timestamp: job.startedAt, job, entry };
  });
  for (const entry of archive) {
    if (!matched.has(entry)) rows.push({ id: entry.folderName || entry.id, timestamp: entry.timestamp, entry });
  }
  return rows.sort((a, b) => (Date.parse(b.timestamp) || 0) - (Date.parse(a.timestamp) || 0));
}

export function buildStateLabel(status?: string): string {
  switch (status) {
    case 'waiting': return 'Waiting for input';
    case 'running': return 'Building';
    case 'completed': return 'Done';
    case 'failed': return 'Failed';
    case 'canceled':
    case 'cancelled': return 'Stopped';
    default: return 'Saved';
  }
}

export function currentProjectJob(jobs: CompanionBuildJob[], selectedID: string, lastObservedID: string) {
  const active = jobs.filter(job => !companionJobIsTerminal(job));
  return active.find(job => job.id === selectedID) || active[0] || jobs.find(job => job.id === lastObservedID);
}

// The server can resolve an alias to the actual project folder when opening it.
export function projectLocalRun<T extends { projectPath: string; jobId: string }>(project: string, jobs: CompanionBuildJob[], run: T, idle: T) {
  if (!project) return idle;
  return canonicalProjectPath(run.projectPath) === canonicalProjectPath(project) || jobs.some(job => job.id === run.jobId) ? run : idle;
}
