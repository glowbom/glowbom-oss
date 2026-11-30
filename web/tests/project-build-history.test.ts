import { describe, expect, test } from 'bun:test';
import { buildStateLabel, currentProjectJob, projectBuildHistory, projectLocalRun } from '../src/lib/project-build-history';
import type { CompanionBuildJob } from '../src/lib/api';

function job(id: string, status = 'running'): CompanionBuildJob {
  return { id, runId: 'run-' + id, startedAt: '2026-11-29T10:00:00Z', projectPath: '/demo', projectId: 'demo', status, output: [] };
}

describe('project build activity', () => {
  test('switching projects clears previous local logs, files and status while retaining the run for its own folder', () => {
    const local = { projectPath: '/A', jobId: 'a', logs: ['A output'], files: ['A.txt'], status: 'completed' };
    const idle = { projectPath: '', jobId: '', logs: [], files: [], status: 'idle' };
    expect(projectLocalRun('/B', [job('b')], local, idle)).toBe(idle);
    expect(projectLocalRun('', [], local, idle)).toBe(idle);
    expect(projectLocalRun('/A/', [], local, idle)).toBe(local);
    expect(projectLocalRun('/alias-for-A', [job('a')], local, idle)).toBe(local);
  });
  test('merges only matching persisted run IDs and keeps older archive entries', () => {
    const first = { id: 'archive-a', runId: 'run-a', timestamp: '2026-11-29T10:15:00Z', instructions: 'Build', taskType: 'refine', folderName: 'a' };
    const older = { ...first, id: 'archive-b', folderName: 'b', runId: undefined, timestamp: '2026-11-28T10:00:00Z' };
    const rows = projectBuildHistory([job('a', 'completed')], [first, older]);
    expect(rows.map(row => row.id)).toEqual(['a', 'b']);
    expect(rows[0].entry).toBe(first);
    expect(rows[0].job?.status).toBe('completed');
  });
  test('follows active work before a finished snapshot and preserves an explicit selection', () => {
    const jobs = [job('a'), job('b', 'waiting'), job('c', 'canceled')];
    expect(currentProjectJob(jobs, '', 'c')?.id).toBe('a');
    expect(currentProjectJob(jobs, 'b', '')?.id).toBe('b');
    expect(currentProjectJob(jobs.slice(2), '', 'c')?.id).toBe('c');
    expect(currentProjectJob([], '', 'c')).toBeUndefined();
    expect(buildStateLabel('canceled')).toBe('Stopped');
    expect(buildStateLabel('waiting')).toBe('Waiting for input');
  });
});
