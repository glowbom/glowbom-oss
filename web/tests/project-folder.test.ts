import { expect, test } from 'bun:test';
import { openCodeApi } from '../src/lib/api';
import { openedProjectPath } from '../src/lib/chat';
import { projectChoices } from '../src/lib/project-choices';
import { projectPreviewPath } from '../src/lib/preview';

test('only Glowbom projects expose their preview, including older projects with no kind', () => {
  const opened = { success: true, path: '/projects/Notes', project: {
    name: 'Notes', version: '1', targets: {}, createdAt: '', updatedAt: '',
  } };
  expect(projectPreviewPath(opened)).toBe(opened.path);
  expect(projectPreviewPath({ ...opened, project: { ...opened.project, kind: 'existing' } })).toBe('');
  expect(projectPreviewPath(null)).toBe('');
});

test('explicit open registers a folder while restoring it only reads its project file', async () => {
  const path = '/projects/Notes & tools';
  const requests: Request[] = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async (url: string, init: RequestInit) => {
    requests.push(new Request(new URL(url, 'http://localhost'), init));
    return Response.json({ success: true, path, project: { kind: 'existing', name: 'Notes & tools' } });
  }) as typeof fetch;
  try {
    expect((await openCodeApi.openFolder(path)).project?.kind).toBe('existing');
    await openCodeApi.getProject(path);
    const [opened, restored] = requests;
    expect(opened.method).toBe('POST');
    expect(new URL(opened.url).pathname).toBe('/api/opencode/project/open-folder');
    expect(await opened.json()).toEqual({ path });
    expect(restored.method).toBe('GET');
    expect(new URL(restored.url).pathname).toBe('/api/opencode/project');
    expect(new URL(restored.url).searchParams.get('path')).toBe(path);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('builds and recent projects keep the resolved folder name supplied by the filesystem', () => {
  const paths = ['/projects/Café', '/projects/Cafe\u0301', '/projects/notes\\'];
  const recent = paths.map(path => ({ path, name: 'Project', lastOpenedAt: '' }));
  for (const path of paths) expect(openedProjectPath('/alias', path)).toBe(path);
  expect(projectChoices(recent, []).map(project => project.path)).toEqual(paths);
});
