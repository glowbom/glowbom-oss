import { useEffect, useRef, useState } from 'react';
import { companionApi } from '../lib/api';

export function useProjectBuildModel(path: string | undefined, restore: (id: string) => void, defaultModel: string) {
  const restoreRef = useRef(restore);
  restoreRef.current = restore;
  const operations = useRef<{ path: string; version: number; controller: AbortController; writes: Promise<void> } | null>(null);
  const [error, setError] = useState('');
  const [unseededPath, setUnseededPath] = useState('');

  useEffect(() => {
    setError('');
    setUnseededPath('');
    if (!path) return;
    const scope = { path, version: 0, controller: new AbortController(), writes: Promise.resolve() };
    operations.current = scope;
    try {
      const saved = localStorage.getItem('glowbom.oss.build-model:' + path);
      if (saved) restoreRef.current(saved);
    } catch { /* Storage can be unavailable in a private browser. */ }
    void companionApi.getBuildModel(path, scope.controller.signal).then(choice => {
      if (scope.controller.signal.aborted || scope.version !== 0 || !choice.available) return;
      if (choice.model) restoreRef.current(choice.model);
      else if (choice.revision === 0) setUnseededPath(path);
    }).catch(() => { /* A local build still works without a phone connection. */ });
    return () => { scope.controller.abort(); operations.current = null; };
  }, [path]);

  useEffect(() => {
    const scope = operations.current;
    if (!scope || !defaultModel || scope.path !== unseededPath || scope.version !== 0) return;
    const controller = new AbortController();
    scope.writes = scope.writes.then(async () => {
      if (controller.signal.aborted || scope.version !== 0) return;
      const choice = await companionApi.setBuildModel(scope.path, defaultModel, controller.signal, 0);
      if (controller.signal.aborted || scope.version !== 0) return;
      setUnseededPath('');
      if (choice.available && choice.model && choice.model !== defaultModel) restoreRef.current(choice.model);
    }).catch(() => {
      if (!controller.signal.aborted && scope.version === 0) setError('Choose a connected model beside Build to share it with your phone.');
    });
    return () => controller.abort();
  }, [path, defaultModel, unseededPath]);

  function save(id: string, sharedId = id) {
    const scope = operations.current;
    if (!scope || scope.path !== path) return;
    try { localStorage.setItem('glowbom.oss.build-model:' + path, id); } catch { /* Keep the in-memory selection. */ }
    const version = ++scope.version;
    const signal = scope.controller.signal;
    setError('');
    // Serialize writes so a slow model validation cannot undo a newer choice.
    scope.writes = scope.writes.then(async () => {
      if (signal.aborted || version !== scope.version) return;
      const previous = await companionApi.getBuildModel(scope.path, signal);
      if (!previous.available || previous.model === sharedId || signal.aborted || version !== scope.version) return;
      const updated = await companionApi.setBuildModel(scope.path, sharedId, signal, previous.revision);
      if (!signal.aborted && version === scope.version && updated.available && updated.model !== sharedId) {
        setError('The phone connection changed its model. Select the model again to share it.');
      }
    }).catch(() => {
      if (!signal.aborted && version === scope.version) setError('Could not share this model with your phone. Check the connection and select it again.');
    });
  }
  return { save, error, onSharedWithoutModel: setUnseededPath };
}
