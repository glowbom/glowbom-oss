import { useEffect, useState } from 'react';
import { ApiError, companionApi, type CompanionBuildJob } from '../lib/api';

const emptyJobs: CompanionBuildJob[] = [];

export function useProjectBuilds(projectPath: string) {
  const [snapshot, setSnapshot] = useState({ path: '', jobs: emptyJobs, error: '' });

  useEffect(() => {
    if (!projectPath) return;
    const controller = new AbortController();
    let loading = false;
    let recover = true;
    let lastResult: string | undefined;
    let saved = new Map<string, CompanionBuildJob>();
    const refresh = async () => {
      if (loading || document.hidden || controller.signal.aborted) return;
      loading = true;
      try {
        const result = await companionApi.getProjectBuilds(projectPath, recover, [...saved.keys()], controller.signal);
        if (controller.signal.aborted) return;
        const fresh = result.jobs.filter(job => job.projectPath === result.path && job.kind === 'build');
        const unchanged = result.unchanged || [];
        const next = JSON.stringify([fresh, unchanged]);
        if (next !== lastResult) {
          const jobs = [...fresh];
          for (const id of unchanged) {
            const previous = saved.get(id);
            if (previous) jobs.push(previous);
          }
          jobs.sort((a, b) => Date.parse(b.startedAt) - Date.parse(a.startedAt));
          saved = new Map(jobs.filter(job => job.finishedAt).map(job => [job.id, job]));
          setSnapshot({ path: projectPath, jobs, error: '' });
        }
        lastResult = next;
        recover = false;
      } catch (cause) {
        if (controller.signal.aborted) return;
        lastResult = undefined;
        recover = true;
        setSnapshot(prev => ({
          path: projectPath,
          jobs: prev.path === projectPath ? prev.jobs : emptyJobs,
          error: cause instanceof ApiError && cause.status === 401 ? 'Open OSS through its launcher to see phone build updates.'
            : cause instanceof ApiError && cause.status === 404 ? 'Restart OSS from the updated source to see phone build updates.'
            : 'Live build updates are unavailable. Reconnecting…',
        }));
      } finally {
        loading = false;
      }
    };
    void refresh();
    const timer = window.setInterval(refresh, 2000);
    window.addEventListener('focus', refresh);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      window.removeEventListener('focus', refresh);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, [projectPath]);

  return snapshot.path === projectPath ? snapshot : { path: projectPath, jobs: emptyJobs, error: '' };
}
