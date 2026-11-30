import { afterEach, expect, test } from 'bun:test';
import { findProjectArchive, saveProjectArchive } from '../src/lib/project-import';

const originalFetch = globalThis.fetch;
afterEach(() => { globalThis.fetch = originalFetch; });

const zip = new File(['project'], 'Notebook.ZIP');
const notes = new File(['notes'], 'notes.txt');
const signal = new AbortController().signal;

test('only ZIP candidates reach inspection and ordinary files remain attachments', async () => {
  const checked: string[] = [];
  globalThis.fetch = (async (_url, init) => {
    const file = (init?.body as FormData).get('file') as File;
    checked.push(file.name);
    expect(init?.signal).toBe(signal);
    return Response.json({ recognized: false });
  }) as typeof fetch;
  expect(await findProjectArchive([notes, zip], signal)).toBeNull();
  expect(checked).toEqual(['Notebook.ZIP']);
});

test('a recognized project in a mixed drop requires a separate import', async () => {
  const inspection = { recognized: true, name: 'Notebook', defaultParent: '/projects' };
  globalThis.fetch = (async () => Response.json(inspection)) as typeof fetch;
  await expect(findProjectArchive([zip, notes], signal)).rejects.toThrow('on its own');
  expect(await findProjectArchive([zip], signal)).toEqual({ file: zip, inspection });
});

test('create forwards the original request ID and requires a confirmed saved folder', async () => {
  globalThis.fetch = (async (url, init) => {
    expect(url).toBe('/api/project-import/create');
    const data = init?.body as FormData;
    expect(data.get('name')).toBe('Notebook');
    expect(data.get('parent')).toBe('/projects');
    expect(data.get('requestId')).toBe('same-request');
    return Response.json({ name: 'Notebook' });
  }) as typeof fetch;
  await expect(saveProjectArchive(zip, 'Notebook', '/projects', 'same-request')).rejects.toThrow('confirm');
});
