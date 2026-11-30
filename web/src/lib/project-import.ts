import { requestJson } from './api';

export interface ImportedProject {
  name: string;
  path: string;
}

interface ProjectInspection {
  recognized: boolean;
  name: string;
  defaultParent: string;
  existing?: ImportedProject;
  warnings?: string[];
}

export interface ProjectArchive {
  file: File;
  inspection: ProjectInspection;
}

export function isZipFile(file: File) {
  return /\.zip$/i.test(file.name) || ['application/zip', 'application/x-zip-compressed'].includes(file.type);
}

export async function findProjectArchive(files: File[], signal: AbortSignal): Promise<ProjectArchive | null> {
  for (const file of files.filter(isZipFile)) {
    const body = new FormData();
    body.append('file', file);
    const inspection = await requestJson<ProjectInspection>('/api/project-import/inspect', { method: 'POST', body, signal });
    if (inspection.recognized) {
      if (files.length > 1) throw new Error('Drop the Glowbom project ZIP on its own to import it.');
      return { file, inspection };
    }
  }
  return null;
}

export async function saveProjectArchive(file: File, name: string, parent: string, requestId: string) {
  const body = new FormData();
  body.append('file', file);
  body.append('name', name);
  body.append('parent', parent);
  body.append('requestId', requestId);
  const result = await requestJson<ImportedProject>('/api/project-import/create', { method: 'POST', body });
  if (!result.path || !result.name) throw new Error('Glowbom could not confirm the saved folder. Retry the import to check it.');
  return result;
}
