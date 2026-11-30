import { AppearancePicker, type AppearanceProps } from './components/AppearancePicker';
import { MediaApprovalEditor } from './components/MediaApprovalEditor';
import { BuildPermissionControl } from './components/BuildPermissionControl';
import { useBuildPermissionChoice } from './hooks/useBuildPermissionChoice';
import { BuildPermissionPrompt } from './components/BuildPermissionPrompt';
import { allBuildPermissionScope } from './lib/agent-permissions';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { StackOpenMenu } from './components/StackOpenMenu';
import { withServerAuthHeaders } from './lib/server-auth';
import { prepareBuildCompletionSound } from './lib/build-completion-sound';
import { ProjectPreview } from './components/ProjectPreview';
import { ProjectImportDialog } from './components/ProjectImportDialog';
import { findProjectArchive, isZipFile, type ProjectArchive } from './lib/project-import';
import { ProjectBuildHistory } from './components/ProjectBuildHistory';
import { useProjectBuilds } from './hooks/useProjectBuilds';
import { currentProjectJob, projectLocalRun } from './lib/project-build-history';
import { buildStatusView } from './lib/build-status';
import { companionJobIsTerminal } from './lib/refine-run-connection';
import { previewRequest, projectPreviewPath, type PreviewTarget } from './lib/preview';
import {
  MODEL_PROVIDERS,
  decodeModelOptionValue,
  encodeModelOptionValue,
  modelCatalogGroups,
  providerDefinition,
  resolveRefineModel,
} from './lib/model-catalog';
import { lineLooksLikeMarkdown, parseConsoleHeading, parseConsoleMarkdown } from './lib/console-render';
import { ApiError, openCodeApi, toErrorMessage } from './lib/api';
import { imageSettingsChangedEvent, imageSourceAccessLabel, imageSourceName, notifyImageSettingsChanged, readIconApiKeys, rememberImageSessionKey } from './lib/project-icon';
import { buildImageSettings, canonicalImageSource, readPrototypeImageSource, rememberPrototypeImageSource, type PrototypeImageSource } from './lib/prototype-images';
import { PrototypeImageSettings } from './components/PrototypeImageSettings';
import { canonicalProjectPath, openedProjectPath, isChatOnlyModel, chatJSON, type ChatModel } from './lib/chat';
import { GlowbomLiveSettings } from './components/GlowbomLiveSettings';
import { PhoneConnectionDialog } from './components/PhoneConnectionDialog';
import { CodexSettings } from './components/CodexSettings';
import { ACPSettings } from './components/ACPSettings';
import { CodexReasoningPicker } from './components/CodexReasoningPicker';
import { selectedCodexReasoningEffort } from './lib/codex-reasoning';
import { BuildModelPicker } from './components/BuildModelPicker';
import { useProjectBuildModel } from './hooks/useProjectBuildModel';
import { agentModels, agentRequestModel, buildPickerGroups, modelBuildAgent, phoneBuildModel, recordedBuildModel, type BuildAgent } from './lib/agent-model-selection';
import { modelAttributionLabel, modelProviderName } from './lib/model-display';
import {
  OPENCODE_DEFAULT_MODEL_VALUE,
  OPENCODE_RECOMMENDED_MODEL_VALUE,
  findChatGPTRecommendedModel,
  resolveOpenCodeModelValue,
} from './lib/opencode-model-recommendation';
import { useRefineRun, type RefineRun } from './hooks/useRefineRun';
import { readVoiceSettings } from './lib/speech';
import { useProjectChoices } from './hooks/useProjectChoices';
import type {
  AuthProviderID,
  ImageProviderID,
  ImageProviderKeyState,
  OpenCodeAvailableProvider,
  ProjectIconSource,
  OpenAIAuthMode,
  OpenAIModelsResponseModel,
  OpenCodeIDE,
  OpenCodeAuthStatus,
  OpenCodeHistoryStatus,
  OpenCodeInstructionPickedFile,
  OpenCodeHealthResponse,
  OpenCodeProjectHistoryAttachment,
  OpenCodeProjectHistoryEntry,
  OpenCodeProjectIDEAction,
  OpenCodeProjectIDEStatusResponse,
  OpenCodeProject,
  OpenCodeProjectEnvelope,
  OpenCodeQuestionItem,
  ProviderID,
  ProviderKeyState,
} from './types/opencode';

type CredentialMode = 'auth' | 'api-key' | 'opencode-config';
const MAX_INSTRUCTION_ATTACHMENT_BYTES = 40 * 1024 * 1024;
const PROJECT_HISTORY_STORAGE_KEY = 'glowbom_oss_project_history';
const LEGACY_PROJECT_HISTORY_STORAGE_KEY = 'glowby_oss_project_history';
const DEFAULT_BUILD_INSTRUCTIONS = 'Make this project production ready. Follow AGENTS.md when present. Read .glowbom/chat.json and .glowbom/prototypes/ when present for the conversation and prototype history.';

const RUN_STATUS_LABEL: Record<string, string> = {
  idle: 'Ready',
  running: 'Building',
  completed: 'Done',
  failed: 'Needs attention',
  cancelled: 'Stopped',
};

const DEFAULT_PROVIDER_KEYS: ProviderKeyState = {
  openaiKey: '',
  anthropicKey: '',
  geminiKey: '',
  fireworksKey: '',
  openrouterKey: '',
  opencodeZenKey: '',
  xaiKey: '',
  elevenLabsKey: '',
};

const PROVIDER_KEYS_STORAGE_KEY = 'glowbom_oss_provider_keys';
const LEGACY_PROVIDER_KEYS_STORAGE_KEY = 'glowby_oss_provider_keys';

function readMigratedLocalStorage(key: string, legacyKey: string): string | null {
  const currentValue = localStorage.getItem(key);
  if (currentValue !== null) {
    return currentValue;
  }

  const legacyValue = localStorage.getItem(legacyKey);
  if (legacyValue !== null) {
    localStorage.setItem(key, legacyValue);
  }
  return legacyValue;
}

function loadProviderKeys(): ProviderKeyState {
  try {
    const raw = readMigratedLocalStorage(PROVIDER_KEYS_STORAGE_KEY, LEGACY_PROVIDER_KEYS_STORAGE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      return { ...DEFAULT_PROVIDER_KEYS, ...parsed };
    }
  } catch {
    // ignore corrupt data
  }
  return { ...DEFAULT_PROVIDER_KEYS };
}

function saveProviderKeys(keys: ProviderKeyState): void {
  try {
    localStorage.setItem(PROVIDER_KEYS_STORAGE_KEY, JSON.stringify(keys));
  } catch {
    // ignore storage errors
  }
}

const DEFAULT_IMAGE_PROVIDER_KEYS: ImageProviderKeyState = {
  openaiImageKey: '',
  geminiImageKey: '',
  xaiImageKey: '',
};

const IMAGE_PROVIDER_KEYS_STORAGE_KEY = 'glowbom_oss_image_provider_keys';

function loadImageProviderKeys(): ImageProviderKeyState {
  try {
    const keys = readIconApiKeys(localStorage);
    return { openaiImageKey: keys['openai-api'] || '', geminiImageKey: keys['gemini-api'] || '', xaiImageKey: keys['xai-api'] || '' };
  } catch { return { ...DEFAULT_IMAGE_PROVIDER_KEYS }; }
}

function saveImageProviderKeys(keys: ImageProviderKeyState): void {
  try {
    localStorage.setItem(IMAGE_PROVIDER_KEYS_STORAGE_KEY, JSON.stringify(keys));
  } catch {
    // ignore storage errors
  }
}

const OPENAI_IMAGE_SOURCE = 'openai-api';
const GEMINI_IMAGE_SOURCE = 'gemini-api';
const XAI_IMAGE_SOURCE = 'xai-api';

const IMAGE_PROVIDERS: Array<{
  id: ImageProviderID;
  label: string;
  source: string;
  keyField: keyof ImageProviderKeyState;
  keyLabel: string;
  keyPlaceholder: string;
}> = [
  {
    id: 'openai',
    label: 'GPT Image 2',
    source: OPENAI_IMAGE_SOURCE,
    keyField: 'openaiImageKey',
    keyLabel: 'OpenAI image key',
    keyPlaceholder: 'sk-...',
  },
  {
    id: 'gemini',
    label: 'Nano Banana 2',
    source: GEMINI_IMAGE_SOURCE,
    keyField: 'geminiImageKey',
    keyLabel: 'Gemini image key',
    keyPlaceholder: 'Gemini key',
  },
  {
    id: 'xai',
    label: 'Grok Imagine Image Quality',
    source: XAI_IMAGE_SOURCE,
    keyField: 'xaiImageKey',
    keyLabel: 'xAI image key',
    keyPlaceholder: 'xAI key',
  },
];

function loadImageSource(): string {
  const source = readPrototypeImageSource();
  return source === 'picsum' ? OPENAI_IMAGE_SOURCE : source;
}

function saveImageSource(value: string): void {
  rememberPrototypeImageSource(value as PrototypeImageSource);
}

const CREDENTIAL_MODE_STORAGE_KEY = 'glowbom_oss_credential_mode';
const LEGACY_CREDENTIAL_MODE_STORAGE_KEY = 'glowby_oss_credential_mode';
const VALID_CREDENTIAL_MODES: CredentialMode[] = ['opencode-config'];

function loadCredentialMode(): CredentialMode {
  try {
    const raw = readMigratedLocalStorage(CREDENTIAL_MODE_STORAGE_KEY, LEGACY_CREDENTIAL_MODE_STORAGE_KEY);
    if (raw && VALID_CREDENTIAL_MODES.includes(raw as CredentialMode)) {
      return raw as CredentialMode;
    }
  } catch {
    // ignore
  }
  return 'opencode-config';
}

function saveCredentialMode(mode: CredentialMode): void {
  try {
    localStorage.setItem(CREDENTIAL_MODE_STORAGE_KEY, mode);
  } catch {
    // ignore
  }
}

const TARGET_SELECTION_STORAGE_KEY = 'glowbom_oss_selected_targets';
const LEGACY_TARGET_SELECTION_STORAGE_KEY = 'glowby_oss_selected_targets';

const BUILD_TARGETS = [
  { id: 'prototype', label: 'Prototype', dir: 'prototype' },
  { id: 'apple', label: 'Apple', dir: 'apple' },
  { id: 'android', label: 'Android', dir: 'android' },
  { id: 'web', label: 'Web', dir: 'web' },
] as const;

const ALL_TARGET_IDS: string[] = BUILD_TARGETS.map((t) => t.id);

function loadSelectedTargets(): string[] {
  try {
    const raw = readMigratedLocalStorage(TARGET_SELECTION_STORAGE_KEY, LEGACY_TARGET_SELECTION_STORAGE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed)) {
        const valid = parsed.filter((id: unknown): id is string => typeof id === 'string' && (ALL_TARGET_IDS.includes(id) || id.startsWith('custom-')));
        return valid.length > 0 ? valid : [...ALL_TARGET_IDS];
      }
    }
  } catch {
    // ignore
  }
  return [...ALL_TARGET_IDS];
}

function saveSelectedTargets(ids: string[]): void {
  try {
    localStorage.setItem(TARGET_SELECTION_STORAGE_KEY, JSON.stringify(ids));
  } catch {
    // ignore
  }
}

function validateImageSource(source: string): string {
  return canonicalImageSource(source) || OPENAI_IMAGE_SOURCE;
}

function suggestBundleID(name: string): string {
  const slug = name
    .toLowerCase()
    .replace(/[^a-z0-9]/g, '.')
    .replace(/\.{2,}/g, '.')
    .replace(/^\.+|\.+$/g, '')
    .split('.')
    .filter(Boolean)
    .map((part) => (/^\d/.test(part) ? `app${part}` : part))
    .join('.');
  return `app.glowbom.${slug || 'myapp'}`;
}

interface ProjectHistoryEntry {
  path: string;
  name: string;
  version: string;
  lastOpenedAt: string;
}

interface HistoryViewEntry extends Omit<OpenCodeProjectHistoryEntry, 'attachments'> {
  attachments: OpenCodeProjectHistoryAttachment[];
  optimistic?: boolean;
  buildTargets?: string[];
}

function IDEQuickActionIcon({ ide }: { ide: OpenCodeIDE }) {
  switch (ide) {
    case 'finder':
      return (
        <svg aria-hidden="true" fill="none" viewBox="0 0 16 16">
          <path
            d="M1.75 4.25a1 1 0 0 1 1-1h3.1l1.2 1.5h6.2a1 1 0 0 1 1 1v5.5a1.5 1.5 0 0 1-1.5 1.5h-10.5a1.5 1.5 0 0 1-1.5-1.5v-7Z"
            stroke="currentColor"
            strokeLinecap="round"
            strokeLinejoin="round"
            strokeWidth="1.3"
          />
          <path d="M2 6h12" stroke="currentColor" strokeLinecap="round" strokeWidth="1.3" />
        </svg>
      );
    case 'xcode':
      return (
        <svg aria-hidden="true" fill="none" viewBox="0 0 16 16">
          <path
            d="M9.66 2.03c-.48.06-1.04.39-1.43.83-.34.38-.63.94-.56 1.5.53.04 1.08-.27 1.45-.71.39-.46.63-1.01.54-1.62Z"
            fill="currentColor"
          />
          <path
            d="M12.94 10.88c-.22.51-.49.98-.83 1.43-.48.64-.88 1.36-1.64 1.37-.66.02-.87-.39-1.76-.39-.88 0-1.13.37-1.74.4-.73.03-1.29-.71-1.78-1.35-1.38-1.8-1.53-4.95-.34-6.73.58-.88 1.53-1.44 2.45-1.44.77 0 1.49.44 1.94.44.44 0 1.27-.54 2.14-.46.36.02 1.38.15 2.04 1.13-.05.04-1.22.73-1.21 2.19.02 1.74 1.53 2.32 1.55 2.33-.01.05-.24.75-.82 1.48Z"
            fill="currentColor"
          />
        </svg>
      );
    case 'android-studio':
      return (
        <svg aria-hidden="true" fill="none" viewBox="0 0 16 16">
          <path d="m5.14 3.28-.92-1.33m6.64 1.33.92-1.33" stroke="currentColor" strokeLinecap="round" strokeWidth="1.15" />
          <path
            d="M4.2 5.88A3.82 3.82 0 0 1 8 3.64a3.82 3.82 0 0 1 3.8 2.24H4.2Z"
            fill="currentColor"
          />
          <circle cx="6.56" cy="4.9" fill="#f7fcfa" r=".42" />
          <circle cx="9.44" cy="4.9" fill="#f7fcfa" r=".42" />
          <rect fill="currentColor" height="5.14" rx="1.35" width="7.08" x="4.46" y="6.28" />
          <rect fill="currentColor" height="2.82" rx=".55" width=".96" x="3.28" y="6.78" />
          <rect fill="currentColor" height="2.82" rx=".55" width=".96" x="11.76" y="6.78" />
          <rect fill="currentColor" height="2.62" rx=".55" width=".96" x="5.68" y="10.72" />
          <rect fill="currentColor" height="2.62" rx=".55" width=".96" x="9.36" y="10.72" />
        </svg>
      );
    case 'vscode':
      return (
        <svg aria-hidden="true" fill="none" viewBox="0 0 16 16">
          <path
            d="m10.8 2.2 3 1.4v8.8l-3 1.4-5.9-5.1 5.9-6.5Z"
            stroke="currentColor"
            strokeLinejoin="round"
            strokeWidth="1.2"
          />
          <path d="M5 5.6 2.3 3.5 1.1 4.7 3.8 8l-2.7 3.3 1.2 1.2L5 10.4" stroke="currentColor" strokeLinejoin="round" strokeWidth="1.2" />
        </svg>
      );
    default:
      return null;
  }
}

function isMultiSelect(prompt: string, inputType?: string): boolean {
  const promptLower = prompt.toLowerCase();
  const typeLower = (inputType || '').toLowerCase();

  if (typeLower.includes('multi') || typeLower.includes('checkbox')) {
    return true;
  }

  return (
    promptLower.includes('select all') ||
    promptLower.includes('choose all') ||
    promptLower.includes('select one or more') ||
    promptLower.includes('choose one or more') ||
    promptLower.includes('multiple')
  );
}

function toggleSelection(current: string[], value: string, multiSelect: boolean): string[] {
  if (!multiSelect) {
    return [value];
  }

  if (current.includes(value)) {
    return current.filter((item) => item !== value);
  }

  return [...current, value];
}

function targetSummary(project: OpenCodeProject | null): Array<{ id: string; stack: string; outputDir: string }> {
  if (!project) {
    return [];
  }

  return Object.entries(project.targets).map(([id, target]) => ({
    id,
    stack: target.stack || 'unknown',
    outputDir: target.outputDir || id,
  }));
}

function formatCredentialType(value?: string): string {
  switch ((value || '').toLowerCase()) {
    case 'oauth':
      return 'ChatGPT OAuth credential';
    case 'api':
      return 'OpenAI API credential';
    case 'none':
      return 'None';
    default:
      return 'Unknown';
  }
}

function formatAuthMode(value?: string): string {
  switch ((value || '').toLowerCase()) {
    case 'api-key':
      return 'API Key';
    case 'codex-jwt':
      return 'ChatGPT Login';
    case 'opencode-config':
      return 'OpenCode Config';
    default:
      return 'Unknown';
  }
}

function formatAttachmentSize(sizeBytes: number): string {
  if (!Number.isFinite(sizeBytes) || sizeBytes <= 0) {
    return '0 B';
  }
  if (sizeBytes < 1024) {
    return `${sizeBytes} B`;
  }

  const kib = sizeBytes / 1024;
  if (kib < 1024) {
    return `${Math.round(kib)} KB`;
  }

  const mib = kib / 1024;
  if (mib < 1024) {
    return `${mib.toFixed(1)} MB`;
  }

  return `${(mib / 1024).toFixed(1)} GB`;
}

function compactPathLabel(path: string): string {
  const trimmed = path.trim();
  if (!trimmed) {
    return 'No project';
  }

  const parts = trimmed.split(/[\\/]/).filter((part) => part.length > 0);
  return parts[parts.length - 1] || trimmed;
}

function compactHistoryText(value: string, maxLength = 180, fallback = 'No saved instructions.') {
  const collapsed = value.trim().replace(/\s+/g, ' ');
  if (!collapsed) {
    return fallback;
  }
  if (collapsed.length <= maxLength) {
    return collapsed;
  }
  return `${collapsed.slice(0, maxLength).trimEnd()}...`;
}

function formatHistoryTimestamp(value: string): string {
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) {
    return value || 'Unknown time';
  }

  return new Intl.DateTimeFormat(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  }).format(parsed);
}

function inferHistoryAttachmentMediaType(mimeType?: string, fileName?: string): string {
  const normalizedMimeType = (mimeType || '').trim().toLowerCase();
  if (normalizedMimeType.startsWith('image/')) {
    return 'screenshot';
  }
  if (normalizedMimeType.startsWith('video/')) {
    return 'video';
  }
  if (normalizedMimeType.startsWith('audio/')) {
    return 'audio';
  }
  if (normalizedMimeType.startsWith('text/')) {
    return 'document';
  }

  const extension = (fileName || '').split('.').pop()?.toLowerCase() || '';
  if (['md', 'txt', 'json', 'yaml', 'yml', 'xml', 'csv', 'pdf'].includes(extension)) {
    return 'document';
  }

  return 'other';
}

function normalizeHistoryEntries(entries: OpenCodeProjectHistoryEntry[]): HistoryViewEntry[] {
  return entries.map((entry) => ({
    ...entry,
    instructions: entry.request ?? entry.instructions,
    // Managed builds stage a separate copy of their prompt as instructions.txt.
    attachments: (entry.attachments || []).filter(file => !entry.runId || (file.filename || file.name) !== 'instructions.txt').map((attachment) => ({
      ...attachment,
      filename: attachment.filename || attachment.name,
      mediaType: attachment.mediaType || inferHistoryAttachmentMediaType(attachment.mimeType, attachment.filename || attachment.name),
      relativePath: attachment.relativePath || attachment.path,
    })),
  }));
}

function historyAttachmentCountLabel(count: number): string {
  return `${count} file${count === 1 ? '' : 's'}`;
}

function normalizeProjectHistory(raw: unknown): ProjectHistoryEntry[] {
  if (!Array.isArray(raw)) {
    return [];
  }

  const seen = new Set<string>();
  const entries: ProjectHistoryEntry[] = [];

  for (const item of raw) {
    if (!item || typeof item !== 'object') {
      continue;
    }

    const path = typeof item.path === 'string' ? canonicalProjectPath(item.path) : '';
    if (!path || seen.has(path)) {
      continue;
    }

    seen.add(path);
    entries.push({
      path,
      name:
        typeof item.name === 'string' && item.name.trim().length > 0
          ? item.name.trim()
          : compactPathLabel(path),
      version: typeof item.version === 'string' ? item.version.trim() : '',
      lastOpenedAt: typeof item.lastOpenedAt === 'string' ? item.lastOpenedAt : '',
    });
  }

  return entries
    .sort((left, right) => right.lastOpenedAt.localeCompare(left.lastOpenedAt))
    .slice(0, 10);
}

function upsertProjectHistory(previous: ProjectHistoryEntry[], entry: ProjectHistoryEntry, requestedPath: string): ProjectHistoryEntry[] {
  const aliases = new Set([canonicalProjectPath(entry.path), canonicalProjectPath(requestedPath)]);
  return normalizeProjectHistory([entry, ...previous.filter(item => !aliases.has(canonicalProjectPath(item.path)))]);
}

function inferProviderFromCustomModel(customModel: string): ProviderID | null {
  const trimmed = customModel.trim();
  const slashIndex = trimmed.indexOf('/');
  if (slashIndex <= 0) {
    return null;
  }

  const providerId = trimmed.slice(0, slashIndex) as ProviderID;
  if (!providerDefinition(providerId)) {
    return null;
  }

  return providerId;
}

function defaultModelOptionValue(dynamicOpenAIModels: OpenAIModelsResponseModel[] = []): string {
  const firstGroup = modelCatalogGroups(dynamicOpenAIModels)[0];
  if (!firstGroup || firstGroup.models.length === 0) {
    return '';
  }

  const firstModel = firstGroup.models[0];
  if (!firstModel) {
    return '';
  }
  return encodeModelOptionValue(firstGroup.provider.id, firstModel.id);
}

function ideActionFor(actions: OpenCodeProjectIDEAction[], ide: OpenCodeIDE): OpenCodeProjectIDEAction | undefined {
  return actions.find((item) => item.ide === ide);
}

function isUnsupportedNativePickerError(error: unknown): boolean {
  if (error instanceof ApiError && error.status === 501) {
    return true;
  }

  return toErrorMessage(error, '').toLowerCase().includes('only available on');
}

export default function App({ runs, ...appearance }: AppearanceProps & { runs: Record<BuildAgent, RefineRun> }) {
  const [agentDriver, setAgentDriver] = useState<BuildAgent>('opencode');
  const [projectEnvelope, setProjectEnvelope] = useState<OpenCodeProjectEnvelope | null>(null);
  const projectPath = projectEnvelope?.path || '';
  const projectBuilds = useProjectBuilds(projectPath);
  const [selectedJobID, setSelectedJobID] = useState('');
  const observed = useRefineRun();
  const idlePresentation = useRef(observed).current;
  const currentJob = currentProjectJob(projectBuilds.jobs, selectedJobID, observed.jobId);
  const localRun = runs[agentDriver];
  const visibleLocal = projectLocalRun(projectPath, projectBuilds.jobs, localRun, idlePresentation);
  const agentBusyInAnotherProject = localRun.isRunning && visibleLocal !== localRun;
  const localJob = projectBuilds.jobs.find(job => job.id === localRun.jobId);
  const showObserved = currentJob && currentJob.id !== localRun.jobId && (
    currentJob.id === selectedJobID || (!visibleLocal.isRunning && (
      !companionJobIsTerminal(currentJob) || Date.parse(currentJob.startedAt) > (visibleLocal.startedAt || 0)
    ))
  );
  const observe = observed.applyCompanionJob;
  useEffect(() => {
    if (showObserved) observe(currentJob, true);
  }, [currentJob, showObserved, observe]);
  const applyLocal = localRun.applyCompanionJob;
  useEffect(() => {
    if (localJob && localRun.isRunning) applyLocal(localJob);
  }, [localJob, localRun.isRunning, applyLocal]);
  const refine = showObserved && observed.jobId === currentJob.id ? observed : visibleLocal;
  const shownJob = refine === observed ? currentJob : localJob;
  const staleActivity = !!projectBuilds.error && !!shownJob && (refine === observed || !refine.isConnected);
  const anyRunning = refine.isRunning || Object.values(runs).some(run => run.isRunning);
  const [showLive, setShowLive] = useState(false);
  const [showPhone, setShowPhone] = useState(false);
  const [connectedModels, setConnectedModels] = useState<ChatModel[]>([]);
  const [agentModel, setAgentModel] = useState('');
  const [agentModelError, setAgentModelError] = useState('');
  const [catalogLoading, setCatalogLoading] = useState(true);
  const [catalogVersion, setCatalogVersion] = useState(0);
  const [openCodeNotice, setOpenCodeNotice] = useState('');
  const buildModelGroups = useMemo(() => buildPickerGroups(connectedModels), [connectedModels]);
  const [codexReasoning, setCodexReasoning] = useState('');
  const availableAgentModels = agentModels(connectedModels, agentDriver);
  const selectedAgentModel = availableAgentModels.find(model => model.id === agentModel);
  useEffect(() => {
    let request: AbortController | null = null;
    const refresh = () => {
      if (document.hidden || request) return;
      const controller = new AbortController(); request = controller;
      setCatalogLoading(true);
      void chatJSON<{ models: ChatModel[]; openCodeNotice?: string }>('models', undefined, controller.signal).then(result => {
        if (!controller.signal.aborted) { setConnectedModels(result.models); setOpenCodeNotice(result.openCodeNotice || ''); setAgentModelError(''); }
      }).catch(error => {
        if (!controller.signal.aborted) setAgentModelError(toErrorMessage(error, 'Could not load connected agent models.'));
      }).finally(() => { if (!controller.signal.aborted) setCatalogLoading(false); if (request === controller) request = null; });
    };
    refresh();
    window.addEventListener('focus', refresh);
    window.addEventListener('glowbom-acp-changed', refresh);
    return () => { request?.abort(); window.removeEventListener('focus', refresh); window.removeEventListener('glowbom-acp-changed', refresh); };
  }, [catalogVersion]);
  useEffect(() => {
    if (!anyRunning && (agentDriver === 'codex' || agentDriver === 'acp') && (!agentModel || modelBuildAgent(agentModel) !== agentDriver)) {
      setAgentModel(availableAgentModels.find(model => model.isDefault)?.id || availableAgentModels[0]?.id || '');
    }
  }, [connectedModels, agentDriver, agentModel, anyRunning]);
  const topbarLogoSrc = `${import.meta.env.BASE_URL}logo-svg.svg`;
  const [health, setHealth] = useState<OpenCodeHealthResponse | null>(null);
  const [authStatus, setAuthStatus] = useState<OpenCodeAuthStatus | null>(null);
  const [healthError, setHealthError] = useState<string | null>(null);
  const [authError, setAuthError] = useState<string | null>(null);
  const [isCheckingSetup, setIsCheckingSetup] = useState(false);

  const [projectPathInput, setProjectPathInput] = useState('');
  const [isPreviewOpen, setIsPreviewOpen] = useState(true);
  const [previewTargets, setPreviewTargets] = useState<{ path: string; targets: PreviewTarget[] }>({ path: '', targets: [] });
  const [projectError, setProjectError] = useState<string | null>(null);
  const [isLoadingProject, setIsLoadingProject] = useState(false);
  const [isPickingFolder, setIsPickingFolder] = useState(false);
  const [folderPickerInfo, setFolderPickerInfo] = useState<string | null>(null);
  const [folderPickerWarning, setFolderPickerWarning] = useState<string | null>(null);
  const [instructionAttachments, setInstructionAttachments] = useState<OpenCodeInstructionPickedFile[]>([]);
  const [isPickingInstructionFiles, setIsPickingInstructionFiles] = useState(false);
  const [instructionPickerInfo, setInstructionPickerInfo] = useState<string | null>(null);
  const [instructionPickerWarning, setInstructionPickerWarning] = useState<string | null>(null);
  const [projectHistory, setProjectHistory] = useState<ProjectHistoryEntry[]>([]);
  const [historyEntries, setHistoryEntries] = useState<HistoryViewEntry[]>([]);
  const historyRequest = useRef(0);
  const projectLoadRequest = useRef(0);
  const ideStatusRequest = useRef(0);
  const [isLoadingHistory, setIsLoadingHistory] = useState(false);
  const [historyError, setHistoryError] = useState<string | null>(null);
  const [historyInfo, setHistoryInfo] = useState<string | null>(null);
  const [optimisticHistoryEntry, setOptimisticHistoryEntry] = useState<HistoryViewEntry | null>(null);
  const [ideStatus, setIdeStatus] = useState<OpenCodeProjectIDEStatusResponse | null>(null);
  const [isLoadingIdeStatus, setIsLoadingIdeStatus] = useState(false);
  const [ideStatusError, setIdeStatusError] = useState<string | null>(null);
  const [ideOpenInfo, setIdeOpenInfo] = useState<string | null>(null);
  const [ideOpenError, setIdeOpenError] = useState<string | null>(null);
  const [openingIDE, setOpeningIDE] = useState<OpenCodeIDE | null>(null);
  const [isRenamingProject, setIsRenamingProject] = useState(false);
  const [renameValue, setRenameValue] = useState('');
  const [renameError, setRenameError] = useState<string | null>(null);

  const [settingsBundleID, setSettingsBundleID] = useState('');
  const [settingsDisplayName, setSettingsDisplayName] = useState('');
  const [settingsBuildNumber, setSettingsBuildNumber] = useState('');
  const [settingsVersion, setSettingsVersion] = useState('');
  const [isSavingSettings, setIsSavingSettings] = useState(false);
  const [settingsInfo, setSettingsInfo] = useState<string | null>(null);
  const [settingsError, setSettingsError] = useState<string | null>(null);
  const [iconPrompt, setIconPrompt] = useState('');
  const [isGeneratingIcon, setIsGeneratingIcon] = useState(false);
  const [iconPreview, setIconPreview] = useState<string | null>(null);
  const [iconInfo, setIconInfo] = useState<string | null>(null);
  const [iconError, setIconError] = useState<string | null>(null);
  const [iconReferenceImage, setIconReferenceImage] = useState<string | null>(null);

  const [providerKeys, setProviderKeys] = useState<ProviderKeyState>(loadProviderKeys);
  const [imageProviderKeys, setImageProviderKeys] = useState<ImageProviderKeyState>(loadImageProviderKeys);
  const [imageSource, setImageSourceRaw] = useState(() => validateImageSource(loadImageSource()));
  const [imageSources, setImageSources] = useState<ProjectIconSource[]>([]);
  const setImageSource = (value: string) => {
    const next = validateImageSource(value);
    saveImageSource(next);
    setImageSourceRaw(next);
  };
  useEffect(() => {
    const refresh = () => {
      setImageSourceRaw(loadImageSource());
      setImageProviderKeys(loadImageProviderKeys());
    };
    window.addEventListener(imageSettingsChangedEvent, refresh);
    return () => window.removeEventListener(imageSettingsChangedEvent, refresh);
  }, []);
  const [cursorModel, setCursorModel] = useState('');
  const setupCheckRef = useRef(0);
  const isCursor = agentDriver === 'cursor';
  const isClaude = agentDriver === 'claude-code';
  const isCodex = agentDriver === 'codex';
  const isACP = agentDriver === 'acp';
  const isCLI = agentDriver !== 'opencode';
  const [claudeModel, setClaudeModel] = useState('default');
  const [credentialMode, setCredentialModeRaw] = useState<CredentialMode>(loadCredentialMode);
  const setCredentialMode = (mode: CredentialMode) => {
    setCredentialModeRaw(mode);
    saveCredentialMode(mode);
  };
  const [authProvider, setAuthProvider] = useState<AuthProviderID>('chatgpt');
  const [isUpdatingAuthConnection, setIsUpdatingAuthConnection] = useState(false);
  const [authConnectionInfo, setAuthConnectionInfo] = useState<string | null>(null);
  const [authConnectionError, setAuthConnectionError] = useState<string | null>(null);

  const [dynamicOpenAIModels, setDynamicOpenAIModels] = useState<OpenAIModelsResponseModel[]>([]);
  const [isLoadingOpenAIModels, setIsLoadingOpenAIModels] = useState(false);
  const [openAIModelsInfo, setOpenAIModelsInfo] = useState<string | null>(null);
  const [openAIModelsWarning, setOpenAIModelsWarning] = useState<string | null>(null);
  const [openCodeConfigProviders, setOpenCodeConfigProviders] = useState<OpenCodeAvailableProvider[]>([]);
  const [selectedOpenCodeModel, setSelectedOpenCodeModel] = useState(OPENCODE_RECOMMENDED_MODEL_VALUE);
  const [isLoadingOpenCodeModels, setIsLoadingOpenCodeModels] = useState(false);
  const [openCodeModelsInfo, setOpenCodeModelsInfo] = useState<string | null>(null);
  const [openCodeModelsWarning, setOpenCodeModelsWarning] = useState<string | null>(null);

  const [selectedModelOption, setSelectedModelOption] = useState(() => defaultModelOptionValue());
  const [customModel, setCustomModel] = useState('');
  const [instructions, setInstructions] = useState(DEFAULT_BUILD_INSTRUCTIONS);
  const [formError, setFormError] = useState<string | null>(null);
  const [isStartingBuild, setIsStartingBuild] = useState(false);
  const startingBuildRef = useRef(false);
  const mountedRef = useRef(true);

  const [simpleAnswerText, setSimpleAnswerText] = useState('');
  const [simpleCustomAnswer, setSimpleCustomAnswer] = useState('');
  const [simpleSelectedOptions, setSimpleSelectedOptions] = useState<string[]>([]);

  const [nestedTextById, setNestedTextById] = useState<Record<string, string>>({});
  const [nestedCustomById, setNestedCustomById] = useState<Record<string, string>>({});
  const [nestedSelectionsById, setNestedSelectionsById] = useState<Record<string, string[]>>({});

  const consoleRef = useRef<HTMLDivElement | null>(null);
  const [autoScrollEnabled, setAutoScrollEnabled] = useState(true);
  const [isProjectPickerOpen, setIsProjectPickerOpen] = useState(false);
  const projectPicker = useProjectChoices(projectHistory, isProjectPickerOpen);
  const [isContextOpen, setIsContextOpen] = useState(false);
  const [isSettingsOpen, setIsSettingsOpen] = useState(false);

  const [isDraggingFiles, setIsDraggingFiles] = useState(false);
  const zipPicker = useRef<HTMLInputElement>(null);
  const projectButton = useRef<HTMLButtonElement>(null);
  const zipCheck = useRef<AbortController | null>(null);
  const [checkingZip, setCheckingZip] = useState(false);
  const [archive, setArchive] = useState<ProjectArchive | null>(null);
  const attachmentBusy = useRef(false);
  const previousRefineStatusRef = useRef(localRun.status);

  const activeProject = projectEnvelope?.project ?? null;
  const existingProject = activeProject?.kind === 'existing';
  const previewProjectPath = projectPreviewPath(projectEnvelope);
  const targetRows = useMemo(() => targetSummary(activeProject), [activeProject]);
  const [selectedTargets, setSelectedTargets] = useState<string[]>(loadSelectedTargets);
  const modelGroups = useMemo(() => modelCatalogGroups(dynamicOpenAIModels), [dynamicOpenAIModels]);
  const isAuthMode = credentialMode === 'auth';
  const isApiKeyMode = credentialMode === 'api-key';
  const isOpenCodeConfigMode = !isCLI && credentialMode === 'opencode-config';
  const effectiveOpenAIAuthMode: OpenAIAuthMode = isAuthMode
    ? 'codex-jwt'
    : isOpenCodeConfigMode
      ? 'opencode-config'
      : 'api-key';
  const isChatGPTConnected =
    authStatus?.openaiCredentialType === 'oauth' || authStatus?.cachedGlowbomAuthMode === 'codex-jwt';
  const authProviderConnected = authProvider === 'chatgpt' && isChatGPTConnected;
  const selectedImageConnection = imageSources.find(source => source.id === imageSource);
  const selectedImageProviderHasKey = Boolean(selectedImageConnection?.available || readIconApiKeys()[imageSource]);

  const visibleModelGroups = useMemo(() => {
    if (isAuthMode) {
      return modelGroups.filter((group) => group.provider.id === 'openai');
    }
    if (isApiKeyMode) {
      return modelGroups;
    }
    return [];
  }, [isApiKeyMode, isAuthMode, modelGroups]);

  const allOptionValues = useMemo(
    () =>
      visibleModelGroups.flatMap((group) =>
        group.models.map((model) => encodeModelOptionValue(group.provider.id, model.id)),
      ),
    [visibleModelGroups],
  );

  const decodedSelection = useMemo(() => decodeModelOptionValue(selectedModelOption), [selectedModelOption]);

  const resolvedSelection = useMemo(() => {
    if (!decodedSelection) {
      return null;
    }
    return resolveRefineModel(decodedSelection.providerId, decodedSelection.modelId);
  }, [decodedSelection]);

  const selectedProvider = resolvedSelection?.providerId || null;
  const selectedProviderDefinition = selectedProvider ? providerDefinition(selectedProvider) : undefined;
  const selectedProviderKeyField = selectedProviderDefinition?.keyField;

  const runLogs = useMemo(() => {
    if (!refine.partialLine) {
      return refine.logs;
    }
    return [...refine.logs, refine.partialLine];
  }, [refine.logs, refine.partialLine]);
  const progress = buildStatusView({
    updates: refine.liveStatuses,
    logs: refine.logs,
    awaitingInput: !!refine.pendingQuestion,
    awaitingPermission: !!refine.pendingPermission,
    awaitingMedia: !!refine.pendingMediaApproval,
  });
  const pendingAction = refine.pendingMediaApproval ? { panel: 'build-media', label: 'Review media' }
    : refine.pendingPermission ? { panel: 'build-permission', label: 'Review permission' }
    : refine.pendingQuestion ? { panel: 'build-question', label: 'Answer question' } : null;
  const submittedModel = recordedBuildModel(shownJob?.model || refine.model, shownJob?.agentDriver || agentDriver);
  const submittedFiles = shownJob?.attachments?.length
    ? shownJob.attachments.map(file => file.filename)
    : shownJob?.submittedFiles || (refine === localRun ? optimisticHistoryEntry?.attachments.map(file => file.name) || [] : []);
  const submittedTargets = shownJob?.buildTargets || shownJob?.targets ||
    (refine === localRun ? optimisticHistoryEntry?.buildTargets : undefined) || [];

  const setupStatusText = health?.healthy ? 'Agent ready' : health ? 'Agent needs setup' : healthError ? 'Check failed' : 'Checking agent';
  const shouldFetchOpenAIModels = isAuthMode && selectedProvider === 'openai';
  const ideActions = useMemo(() => ideStatus?.actions ?? [], [ideStatus?.actions]);
  const finderAction = useMemo(() => ideActionFor(ideActions, 'finder'), [ideActions]);
  const xcodeAction = useMemo(() => ideActionFor(ideActions, 'xcode'), [ideActions]);
  const androidStudioAction = useMemo(() => ideActionFor(ideActions, 'android-studio'), [ideActions]);
  const vscodeAction = useMemo(() => ideActionFor(ideActions, 'vscode'), [ideActions]);
  const selectedProjectPath = projectPath.trim();
  const unappliedFolder = isProjectPickerOpen && projectPathInput.trim() !== selectedProjectPath;
  const canOpenTypedFolder = Boolean(projectPathInput.trim()) && (unappliedFolder || !activeProject || Boolean(projectError));
  useEffect(() => {
    if (!isProjectPickerOpen) setProjectPathInput(selectedProjectPath);
  }, [isProjectPickerOpen, selectedProjectPath]);
  const buildPermission = useBuildPermissionChoice(JSON.stringify([selectedProjectPath, agentDriver, cursorModel, claudeModel, agentModel, codexReasoning, selectedOpenCodeModel, selectedModelOption, customModel]));
  const effectiveOpenCodeModel = selectedOpenCodeModel;
  const buildScopeRef = useRef({ path: selectedProjectPath, driver: agentDriver, revision: 0, running: refine.isRunning });
  if (buildScopeRef.current.path !== selectedProjectPath || buildScopeRef.current.driver !== agentDriver || buildScopeRef.current.running !== refine.isRunning) {
    buildScopeRef.current.path = selectedProjectPath;
    buildScopeRef.current.driver = agentDriver;
    buildScopeRef.current.revision++;
  }
  buildScopeRef.current.running = refine.isRunning;
  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);
  const buildTargets = useMemo(() => [
    ...BUILD_TARGETS,
    ...(previewTargets.path === selectedProjectPath ? previewTargets.targets : [])
      .filter((target) => target.target.startsWith('custom-'))
      .map((target) => ({ id: target.target, label: target.name, dir: target.directory })),
  ], [previewTargets, selectedProjectPath]);
  const selectedBuildTargets = useMemo(() => {
    return selectedTargets.filter((id) => buildTargets.some((target) => target.id === id));
  }, [selectedTargets, buildTargets]);
  const handlePreviewTargets = useCallback((path: string, targets: PreviewTarget[]) => {
    setPreviewTargets({ path, targets });
  }, []);
  const handleStackAdded = useCallback((targetID: string) => {
    setSelectedTargets([targetID]);
    saveSelectedTargets([targetID]);
  }, []);
  const attachmentCount = instructionAttachments.length;
  const recommendedOpenCodeModel = useMemo(
    () => findChatGPTRecommendedModel(authStatus?.openaiCredentialType, openCodeConfigProviders),
    [authStatus?.openaiCredentialType, openCodeConfigProviders],
  );
  const resolvedOpenCodeModelValue = useMemo(
    () => resolveOpenCodeModelValue(effectiveOpenCodeModel, recommendedOpenCodeModel),
    [recommendedOpenCodeModel, effectiveOpenCodeModel],
  );
  // Use the folder returned by a successful open, never text still being edited in the picker.
  const phoneProjectPath = projectPath || undefined;
  const phoneProject = activeProject && phoneProjectPath
    ? { path: phoneProjectPath, name: activeProject.name?.trim() || compactPathLabel(phoneProjectPath) }
    : null;
  const initialPhoneModel = phoneBuildModel(agentDriver, connectedModels, {
    cursor: cursorModel, claude: claudeModel, agent: selectedAgentModel?.id,
    openCode: isOpenCodeConfigMode ? resolvedOpenCodeModelValue : customModel.trim() || resolvedSelection?.value,
  });
  const selectedCatalogID = initialPhoneModel || ((isCodex || isACP) ? agentModel : isOpenCodeConfigMode ? resolvedOpenCodeModelValue : '');
  function applyBuildModel(id: string) {
    const driver = modelBuildAgent(id);
    setAgentDriver(driver);
    if (driver === 'codex' || driver === 'acp') setAgentModel(id);
    else if (driver === 'cursor') setCursorModel(id.slice('cursor/'.length));
    else if (driver === 'claude-code') setClaudeModel(id.slice('claude-code/'.length));
    else {
      setCredentialMode('opencode-config');
      setSelectedOpenCodeModel(id);
    }
  }
  const projectBuildModel = useProjectBuildModel(phoneProjectPath, applyBuildModel, initialPhoneModel);
  function chooseBuildModel(id: string) {
    applyBuildModel(id);
    const sharedId = id === OPENCODE_RECOMMENDED_MODEL_VALUE ? recommendedOpenCodeModel?.value || OPENCODE_DEFAULT_MODEL_VALUE : id;
    const shareable = buildModelGroups.some(group => group.models.some(model =>
      sharedId === OPENCODE_DEFAULT_MODEL_VALUE ? modelBuildAgent(model.id) === 'opencode' : model.id === sharedId));
    projectBuildModel.save(id, shareable ? sharedId : '');
  }

  const selectedOpenCodeModelLabel = useMemo(() => {
    if (effectiveOpenCodeModel === OPENCODE_RECOMMENDED_MODEL_VALUE) {
      return recommendedOpenCodeModel?.fullLabel || 'OpenCode default';
    }
    if (!effectiveOpenCodeModel || effectiveOpenCodeModel === OPENCODE_DEFAULT_MODEL_VALUE) {
      return 'OpenCode default';
    }

    for (const provider of openCodeConfigProviders) {
      const matchingModel = provider.models.find((model) => `${provider.id}/${model.id}` === effectiveOpenCodeModel);
      if (matchingModel) {
        return `${modelProviderName(provider.id, provider.displayName || provider.id)} · ${matchingModel.displayName || matchingModel.id}`;
      }
    }

    return effectiveOpenCodeModel;
  }, [openCodeConfigProviders, recommendedOpenCodeModel, effectiveOpenCodeModel]);
  const systemNeedsAttention = Boolean(
    healthError || health?.healthy === false || (!isCLI && (authError || authStatus?.serverRunning === false)),
  );
  const systemStatusSummary = useMemo(() => {
    if (healthError) {
      return 'Health check failed';
    }
    if (!health && !authStatus && !authError) {
      return 'Checking setup';
    }
    if (health?.healthy === false) {
      return 'Agent needs setup';
    }
    if (!isCLI && authError) {
      return 'Auth check failed';
    }
    if (!isCLI && authStatus?.serverRunning === false) {
      return 'Agent server stopped';
    }
    return 'Local backend ready';
  }, [authError, authStatus, health, healthError, isCLI]);
  const agentStatusSummary = useMemo(() => {
    if (isCodex || isACP) return selectedAgentModel?.name || 'Choose a connected agent model';
    if (isClaude) return `Claude Code: ${claudeModel}`;
    if (isCursor) return cursorModel.trim() ? `Cursor: ${cursorModel.trim()}` : 'Cursor default';
    if (isOpenCodeConfigMode) {
      return selectedOpenCodeModelLabel;
    }

    if (customModel.trim()) {
      return customModel.trim();
    }

    if (resolvedSelection) {
      return resolvedSelection.label;
    }

    if (isAuthMode) {
      return isChatGPTConnected ? 'ChatGPT connected' : 'Connect ChatGPT';
    }

    return 'Choose a model';
  }, [
    customModel,
    isCodex,
    isACP,
    selectedAgentModel,
    isCursor,
    cursorModel,
    isClaude,
    claudeModel,
    isAuthMode,
    isChatGPTConnected,
    isOpenCodeConfigMode,
    selectedOpenCodeModelLabel,
    resolvedSelection,
  ]);
  const imageProviderStatusSummary = selectedImageConnection
    ? `${imageSourceName(selectedImageConnection)} · ${imageSourceAccessLabel(selectedImageConnection, readIconApiKeys())}`
    : 'Review image source';
  const projectButtonLabel = activeProject?.name || (selectedProjectPath ? compactPathLabel(selectedProjectPath) : 'Project');


  const refreshProjectHistory = useCallback(
    async (
      pathOverride?: string,
      options: {
        silent?: boolean;
        clearOptimisticOnSuccess?: boolean;
      } = {},
    ) => {
      const request = ++historyRequest.current;
      const trimmedPath = (pathOverride ?? projectPath).trim();
      if (!trimmedPath) {
        setHistoryEntries([]);
        if (!options.silent) {
          setHistoryError(null);
          setIsLoadingHistory(false);
        }
        return false;
      }

      if (!options.silent) {
        setIsLoadingHistory(true);
        setHistoryError(null);
      }

      try {
        const response = await openCodeApi.getProjectHistory(trimmedPath);
        if (request !== historyRequest.current) return false;
        if (!response.success) {
          throw new Error(response.error || 'Failed to load build history.');
        }

        setHistoryEntries(normalizeHistoryEntries(response.entries || []));
        setHistoryError(null);
        if (options.clearOptimisticOnSuccess) {
          setOptimisticHistoryEntry(null);
        }
        return true;
      } catch (error) {
        if (request === historyRequest.current) {
          setHistoryError(toErrorMessage(error, 'Failed to load build history.'));
        }
        return false;
      } finally {
        if (request === historyRequest.current) {
          setIsLoadingHistory(false);
        }
      }
    },
    [projectPath],
  );

  useEffect(() => {
    if (allOptionValues.length === 0) {
      if (selectedModelOption !== '') {
        setSelectedModelOption('');
      }
      return;
    }

    if (decodedSelection) {
      const normalizedSelection = encodeModelOptionValue(decodedSelection.providerId, decodedSelection.modelId);
      if (normalizedSelection !== selectedModelOption && allOptionValues.includes(normalizedSelection)) {
        setSelectedModelOption(normalizedSelection);
        return;
      }
    }

    if (!selectedModelOption || !allOptionValues.includes(selectedModelOption)) {
      setSelectedModelOption(allOptionValues[0] || '');
    }
  }, [allOptionValues, decodedSelection, selectedModelOption]);

  const refreshSetup = async () => {
    const check = ++setupCheckRef.current;
    setIsCheckingSetup(true);
    setHealth(null);
    setHealthError(null);
    setAuthError(null);
    try {
      const healthResult = await openCodeApi.getHealth(agentDriver);
      if (check !== setupCheckRef.current) return;
      setHealth(healthResult);
    } catch (error) {
      if (check !== setupCheckRef.current) return;
      setHealthError(toErrorMessage(error, 'Failed to check agent availability.'));
    }
    if (!isCLI) {
      try {
        const authResult = await openCodeApi.getAuthStatus();
        if (check !== setupCheckRef.current) return;
        setAuthStatus(authResult);
      } catch (error) {
        if (check !== setupCheckRef.current) return;
        setAuthStatus(null);
        setAuthError(toErrorMessage(error, 'Failed to fetch auth status.'));
      }
    }
    setIsCheckingSetup(false);
  };

  const refreshIDEStatus = async (path: string) => {
    const request = ++ideStatusRequest.current;
    const trimmedPath = path.trim();
    if (!trimmedPath) {
      setIdeStatus(null);
      setIdeStatusError(null);
      return;
    }

    setIsLoadingIdeStatus(true);
    setIdeStatusError(null);

    try {
      const response = await openCodeApi.getProjectIDEStatus(trimmedPath);
      if (request !== ideStatusRequest.current) return;
      if (!response.success) {
        throw new Error(response.error || 'Failed to inspect project structure.');
      }
      setIdeStatus(response);
    } catch (error) {
      if (request !== ideStatusRequest.current) return;
      setIdeStatus(null);
      setIdeStatusError(toErrorMessage(error, 'Failed to inspect IDE project folders.'));
    } finally {
      if (request === ideStatusRequest.current) setIsLoadingIdeStatus(false);
    }
  };

  useEffect(() => {
    try {
      const raw = readMigratedLocalStorage(PROJECT_HISTORY_STORAGE_KEY, LEGACY_PROJECT_HISTORY_STORAGE_KEY);
      const history = normalizeProjectHistory(JSON.parse(raw || '[]'));
      const lastProject = history[0];
      setProjectHistory(history);
      if (lastProject?.path) {
        void loadProject(lastProject.path);
      }
    } catch {
      setProjectHistory([]);
    }
  }, []);

  useEffect(() => {
    void refreshSetup();
    return () => { setupCheckRef.current++; };
  }, [agentDriver]);

  useEffect(() => {
    const container = consoleRef.current;
    if (!container || !autoScrollEnabled) {
      return;
    }

    container.scrollTop = container.scrollHeight;
  }, [
    autoScrollEnabled,
    runLogs,
    refine.pendingQuestion,
    refine.pendingPermission,
    refine.pendingMediaApproval,
  ]);

  useEffect(() => {
    setSimpleAnswerText('');
    setSimpleCustomAnswer('');
    setSimpleSelectedOptions([]);
    setNestedTextById({});
    setNestedCustomById({});
    setNestedSelectionsById({});
  }, [refine.pendingQuestion?.id]);

  useEffect(() => {
    let cancelled = false;

    if (!shouldFetchOpenAIModels) {
      setDynamicOpenAIModels([]);
      setOpenAIModelsInfo(null);
      setOpenAIModelsWarning(null);
      setIsLoadingOpenAIModels(false);
      return;
    }

    if (!isChatGPTConnected) {
      setDynamicOpenAIModels([]);
      setOpenAIModelsInfo(null);
      setOpenAIModelsWarning('Connect ChatGPT to load live OpenAI models.');
      setIsLoadingOpenAIModels(false);
      return;
    }

    setIsLoadingOpenAIModels(true);
    setOpenAIModelsInfo(null);
    setOpenAIModelsWarning(null);

    void openCodeApi
      .fetchOpenAIModels({
        projectPath: projectPath.trim() || undefined,
        openaiAuthMode: effectiveOpenAIAuthMode,
      })
      .then((response) => {
        if (cancelled) {
          return;
        }

        setDynamicOpenAIModels(response.models || []);
        setOpenAIModelsInfo(`Loaded ${response.models.length} OpenAI models from your local backend.`);

        if (response.debug?.usedFallbackAllowlist) {
          setOpenAIModelsWarning('Dynamic model catalog returned fallback defaults. You can still continue.');
        } else {
          setOpenAIModelsWarning(null);
        }
      })
      .catch((error) => {
        if (cancelled) {
          return;
        }

        setDynamicOpenAIModels([]);
        setOpenAIModelsInfo(null);
        setOpenAIModelsWarning(
          `Could not load dynamic OpenAI models. Showing fallback defaults. ${toErrorMessage(error, '')}`.trim(),
        );
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoadingOpenAIModels(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [
    effectiveOpenAIAuthMode,
    projectPath,
    isChatGPTConnected,
    shouldFetchOpenAIModels,
  ]);

  useEffect(() => {
    let cancelled = false;

    if (!isOpenCodeConfigMode) {
      setOpenCodeConfigProviders([]);
      setOpenCodeModelsInfo(null);
      setOpenCodeModelsWarning(null);
      setIsLoadingOpenCodeModels(false);
      return;
    }

    setIsLoadingOpenCodeModels(true);
    setOpenCodeModelsInfo(null);
    setOpenCodeModelsWarning(null);

    void openCodeApi
      .fetchOpenCodeAvailableModels({
        projectPath: projectPath.trim() || undefined,
        openaiAuthMode: effectiveOpenAIAuthMode,
        openaiKey: providerKeys.openaiKey.trim() || undefined,
        anthropicKey: providerKeys.anthropicKey.trim() || undefined,
        geminiKey: providerKeys.geminiKey.trim() || undefined,
        fireworksKey: providerKeys.fireworksKey.trim() || undefined,
        openrouterKey: providerKeys.openrouterKey.trim() || undefined,
        opencodeZenKey: providerKeys.opencodeZenKey.trim() || undefined,
        xaiKey: providerKeys.xaiKey.trim() || undefined,
      })
      .then((response) => {
        if (cancelled) {
          return;
        }

        const providers = response.providers || [];
        setOpenCodeConfigProviders(providers);
        const modelCount = providers.reduce((sum, provider) => sum + provider.models.length, 0);
        setOpenCodeModelsInfo(
          `Loaded ${providers.length} provider${providers.length === 1 ? '' : 's'} and ${modelCount} model${modelCount === 1 ? '' : 's'} from OpenCode config.`,
        );
        if (modelCount === 0) {
          setOpenCodeModelsWarning('OpenCode returned no models. Configure a provider in OpenCode, then refresh Settings.');
        } else {
          setOpenCodeModelsWarning(null);
        }
      })
      .catch((error) => {
        if (cancelled) {
          return;
        }

        setOpenCodeConfigProviders([]);
        setOpenCodeModelsInfo(null);
        setOpenCodeModelsWarning(
          `Could not load the OpenCode provider catalog. Check your OpenCode setup, then refresh Settings. ${toErrorMessage(error, '')}`.trim(),
        );
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoadingOpenCodeModels(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [
    effectiveOpenAIAuthMode,
    isOpenCodeConfigMode,
    projectPath,
    providerKeys.anthropicKey,
    providerKeys.fireworksKey,
    providerKeys.geminiKey,
    providerKeys.openaiKey,
    providerKeys.opencodeZenKey,
    providerKeys.openrouterKey,
    providerKeys.xaiKey,
  ]);

  useEffect(() => {
    if (!activeProject) return;
    let cancelled = false;
    const name = activeProject.name || '';
    setSettingsBundleID(activeProject.bundleID || suggestBundleID(name));
    setSettingsDisplayName(activeProject.displayName || name);
    setSettingsBuildNumber(activeProject.buildNumber || '1');
    setSettingsVersion(activeProject.version || '1.0');
    setSettingsInfo(null);
    setSettingsError(null);
    setIconInfo(null);
    setIconError(null);
    setIconReferenceImage(null);

    // Load existing icon
    const trimmedPath = projectPath.trim();
    if (trimmedPath) {
      openCodeApi.getProjectIcon(trimmedPath).then((result) => {
        if (!cancelled) setIconPreview(result.exists && result.image ? result.image : null);
      }).catch(() => {
        if (!cancelled) setIconPreview(null);
      });
    } else {
      setIconPreview(null);
    }
    return () => { cancelled = true; };
  }, [activeProject, projectPath]);

  const toggleTarget = useCallback((targetId: string) => {
    setSelectedTargets(() => {
      if (selectedBuildTargets.includes(targetId) && selectedBuildTargets.length === 1) return selectedBuildTargets;
      const next = selectedBuildTargets.includes(targetId)
        ? selectedBuildTargets.filter((id) => id !== targetId)
        : [...selectedBuildTargets, targetId];
      saveSelectedTargets(next);
      return next;
    });
  }, [selectedBuildTargets]);

  useEffect(() => {
    if (!isProjectPickerOpen || refine.isRunning || !activeProject || !selectedProjectPath) {
      return;
    }

    void refreshProjectHistory(selectedProjectPath);
  }, [activeProject, isProjectPickerOpen, refreshProjectHistory, refine.isRunning, selectedProjectPath]);

  const completedJobs = projectBuilds.jobs.filter(companionJobIsTerminal).map(job => job.id).join(',');
  useEffect(() => {
    if (projectPath && completedJobs) void refreshProjectHistory(projectPath, { silent: true });
  }, [projectPath, completedJobs, refreshProjectHistory]);

  useEffect(() => {
    const previousStatus = previousRefineStatusRef.current;
    previousRefineStatusRef.current = localRun.status;

    if (previousStatus !== 'running' || localRun.status === 'running') {
      return;
    }

    setOptimisticHistoryEntry((previous) => {
      if (!previous) {
        return previous;
      }

      return {
        ...previous,
        status: localRun.status as OpenCodeHistoryStatus,
        outputSummary: localRun.summary || previous.outputSummary,
      };
    });
    if (!selectedProjectPath) {
      return;
    }

    void refreshProjectHistory(selectedProjectPath, { clearOptimisticOnSuccess: true });
  }, [localRun.status, localRun.summary, refreshProjectHistory, selectedProjectPath]);

  const updateProviderKey = (field: keyof ProviderKeyState, value: string) => {
    setProviderKeys((previous) => {
      const next = { ...previous, [field]: value };
      saveProviderKeys(next);
      return next;
    });
  };

  const updateImageProviderKey = (field: keyof ImageProviderKeyState, value: string) => {
    const next = { ...imageProviderKeys, [field]: value };
    saveImageProviderKeys(next);
    setImageProviderKeys(next);
    const source = IMAGE_PROVIDERS.find(provider => provider.keyField === field)?.source;
    if (source) rememberImageSessionKey(source, '');
    else notifyImageSettingsChanged();
  };

  const toggleProjectPicker = () => {
    setIsProjectPickerOpen((previous) => {
      const next = !previous;
      if (next) {
        setIsContextOpen(false);
        setIsSettingsOpen(false);
      }
      return next;
    });
  };

  const toggleContextPanel = () => {
    setIsContextOpen((previous) => {
      const next = !previous;
      if (next) {
        setIsProjectPickerOpen(false);
        setIsSettingsOpen(false);
      }
      return next;
    });
  };

  const toggleSettingsPanel = () => {
    setIsSettingsOpen((previous) => {
      const next = !previous;
      if (next) {
        setIsProjectPickerOpen(false);
        setIsContextOpen(false);
      }
      return next;
    });
  };

  const invalidateProjectLoad = () => {
    projectLoadRequest.current++;
    ideStatusRequest.current++;
    historyRequest.current++;
    setIsLoadingProject(false);
    setIsLoadingIdeStatus(false);
    setIsLoadingHistory(false);
  };

  const clearProjectSelection = () => {
    invalidateProjectLoad();
    setProjectPathInput('');
    setProjectEnvelope(null);
    setProjectError(null);
    setFolderPickerInfo(null);
    setFolderPickerWarning(null);
    setIdeStatus(null);
    setIdeStatusError(null);
    setIdeOpenInfo(null);
    setIdeOpenError(null);
    setHistoryEntries([]);
    setHistoryError(null);
    setHistoryInfo(null);
    setOptimisticHistoryEntry(null);
    setIsProjectPickerOpen(false);
  };

  const onConsoleScroll = () => {
    const element = consoleRef.current;
    if (!element) {
      return;
    }

    const distanceFromBottom = element.scrollHeight - element.scrollTop - element.clientHeight;
    setAutoScrollEnabled(distanceFromBottom < 24);
  };

  const openFolderPicker = async () => {
    const request = projectLoadRequest.current;
    setFolderPickerInfo(null);
    setFolderPickerWarning(null);
    setIsPickingFolder(true);

    try {
      const response = await openCodeApi.pickProjectFolder();
      if (request !== projectLoadRequest.current) return;

      if (response.success && response.path) {
        setProjectPathInput(response.path);
        setIsPickingFolder(false);
        const projectLoaded = await loadProject(response.path, true);
        if (projectLoaded) {
          setFolderPickerInfo('Project folder loaded locally.');
        }
        return;
      }

      if (response.success && response.canceled) {
        setFolderPickerInfo('Folder selection canceled.');
        return;
      }

      const apiMessage = (response.error || '').trim();
      if (apiMessage) {
        if (apiMessage.toLowerCase().includes('only available on')) {
          setFolderPickerWarning('This built-in folder picker is not available on this platform. Paste the project path manually.');
        } else {
          setFolderPickerWarning(`${apiMessage} Paste the project path manually if needed.`);
        }
        return;
      }
    } catch (error) {
      if (isUnsupportedNativePickerError(error)) {
        setFolderPickerWarning('This built-in folder picker is not available on this platform. Paste the project path manually.');
        return;
      }

      const message = toErrorMessage(error, 'unknown error').toLowerCase();
      if (message.includes('404') || message.includes('not found')) {
        setFolderPickerWarning(
          'Native folder picker API is unavailable. Restart the backend from latest code, then try again.',
        );
      } else {
        setFolderPickerWarning(
          `Native folder picker unavailable: ${toErrorMessage(error, 'unknown error')}. Paste the project path manually.`,
        );
      }
      return;
    } finally {
      setIsPickingFolder(false);
    }
  };

  const attachDroppedFiles = async (files: File[]) => {
    if (refine.isRunning || attachmentBusy.current || files.length === 0) return;
    setIsContextOpen(true);
    setInstructionPickerInfo(null);
    setInstructionPickerWarning(null);
    if (files.length > 20 || files.reduce((sum, file) => sum + file.size, 0) > MAX_INSTRUCTION_ATTACHMENT_BYTES) {
      setInstructionPickerWarning('Drop up to 20 files totaling no more than 40MB.');
      return;
    }
    attachmentBusy.current = true;
    setIsPickingInstructionFiles(true);
    try {
      const body = new FormData();
      for (const file of files) body.append('files', file);
      const response = await fetch('/api/opencode/instructions/upload', { method: 'POST', headers: withServerAuthHeaders(), body });
      if (!response.ok) throw new Error((await response.text()).trim());
      const data = await response.json() as { files: typeof instructionAttachments };
      setInstructionAttachments((previous) => [...previous, ...data.files]);
      setInstructionPickerInfo(`Attached ${data.files.length} file(s) for this build.`);
    } catch (error) {
      setInstructionPickerWarning(toErrorMessage(error, 'Could not attach files.'));
    } finally {
      attachmentBusy.current = false;
      setIsPickingInstructionFiles(false);
    }
  };

  useEffect(() => {
    setCheckingZip(false);
    return () => {
      zipCheck.current?.abort();
      zipCheck.current = null;
    };
  }, [projectPath, isStartingBuild, anyRunning, isLoadingProject, isPickingFolder, isPickingInstructionFiles, showLive, showPhone]);

  const fileDropBusy = anyRunning || isStartingBuild || isLoadingProject || isPickingFolder || isPickingInstructionFiles;
  const receiveProjectFiles = async (files: File[], importOnly = false) => {
    if (!files.length || fileDropBusy || zipCheck.current || archive) return;
    if (!files.some(isZipFile)) {
      if (importOnly) setFolderPickerWarning('Choose a project ZIP downloaded from Glowbom.');
      else await attachDroppedFiles(files);
      return;
    }
    const check = new AbortController();
    zipCheck.current = check;
    setCheckingZip(true);
    setFolderPickerWarning(null);
    try {
      const result = await findProjectArchive(files, check.signal);
      if (check.signal.aborted) return;
      if (result) setArchive(result);
      else if (importOnly) setFolderPickerWarning('This ZIP has no Glowbom project. Choose a project ZIP downloaded from Glowbom.');
      else await attachDroppedFiles(files);
    } catch (cause) {
      if (!check.signal.aborted) {
        setFolderPickerWarning(toErrorMessage(cause, 'Could not read this project ZIP. Choose it again.'));
        setIsProjectPickerOpen(true);
      }
    } finally {
      if (zipCheck.current === check) {
        zipCheck.current = null;
        setCheckingZip(false);
      }
    }
  };

  const pickInstructionFiles = async () => {
    if (refine.isRunning || attachmentBusy.current) return;
    attachmentBusy.current = true;
    setInstructionPickerInfo(null);
    setInstructionPickerWarning(null);
    setIsPickingInstructionFiles(true);

    try {
      const response = await openCodeApi.pickInstructionFiles();
      if (response.success && response.canceled) {
        setInstructionPickerInfo('Attachment selection canceled.');
        return;
      }

      if (!response.success) {
        throw new Error(response.error || 'Failed to open local file picker.');
      }

      const pickedFiles = (response.files || []).filter((file) => file.path.trim().length > 0);
      if (pickedFiles.length === 0) {
        setInstructionPickerWarning('No files were selected.');
        return;
      }

      const oversizeFiles = pickedFiles.filter((file) => file.sizeBytes > MAX_INSTRUCTION_ATTACHMENT_BYTES);
      if (oversizeFiles.length > 0) {
        const first = oversizeFiles[0];
        if (first) {
          setInstructionPickerWarning(
            `"${first.name}" exceeds the 40MB limit (${formatAttachmentSize(first.sizeBytes)}). Remove it and try again.`,
          );
        }
      }

      setInstructionAttachments((previous) => {
        const merged = [...previous];
        for (const file of pickedFiles) {
          const exists = merged.some((entry) => entry.path === file.path);
          if (!exists) {
            merged.push(file);
          }
        }
        return merged;
      });

      const addedCount = pickedFiles.length;
      setInstructionPickerInfo(`Attached ${addedCount} local file${addedCount === 1 ? '' : 's'} for this build.`);
    } catch (error) {
      if (isUnsupportedNativePickerError(error)) {
        setInstructionPickerWarning('This built-in file picker is not available on this platform.');
        return;
      }

      const message = toErrorMessage(error, 'unknown error').toLowerCase();
      if (message.includes('404') || message.includes('not found')) {
        setInstructionPickerWarning(
          'Instruction file picker API is unavailable. Restart the backend from latest code, then try again.',
        );
      } else {
        setInstructionPickerWarning(
          `Could not open local file picker: ${toErrorMessage(error, 'unknown error')}.`,
        );
      }
    } finally {
      setIsPickingInstructionFiles(false);
      attachmentBusy.current = false;
    }
  };

  const loadProject = async (path: string, explicitFolder = false) => {
    const trimmedPath = path.trim();
    if (!trimmedPath) {
      setProjectError('Enter the path to a local folder.');
      return false;
    }

    const request = ++projectLoadRequest.current;
    const current = () => mountedRef.current && request === projectLoadRequest.current;
    setProjectError(null);
    setFolderPickerInfo(null);
    setFolderPickerWarning(null);
    setIsLoadingProject(true);

    try {
      const envelope = await (explicitFolder ? openCodeApi.openFolder(trimmedPath) : openCodeApi.getProject(trimmedPath));
      if (!current()) return false;
      if (!envelope.success || !envelope.project) {
        throw new Error(envelope.error || 'Could not open this project folder.');
      }
      const root = openedProjectPath(trimmedPath, envelope.path || envelope.paths?.Root || envelope.paths?.root);
      setProjectPathInput(root);
      setProjectEnvelope({ ...envelope, path: root });
      setFormError(null);
      setIdeStatus(null);
      setIdeStatusError(null);
      setIdeOpenInfo(null);
      setIdeOpenError(null);
      setHistoryEntries([]);
      setHistoryError(null);
      setHistoryInfo(null);
      setOptimisticHistoryEntry(null);
      if (envelope.project.kind === 'existing') {
        setInstructions(previous => previous === DEFAULT_BUILD_INSTRUCTIONS ? '' : previous);
      }
      setProjectHistory((previous) => {
        const next = upsertProjectHistory(previous, {
          path: root,
          name: envelope.project?.name?.trim() || compactPathLabel(root),
          version: envelope.project?.version?.trim() || '',
          lastOpenedAt: new Date().toISOString(),
        }, trimmedPath);
        try {
          window.localStorage.setItem(PROJECT_HISTORY_STORAGE_KEY, JSON.stringify(next));
        } catch {}
        return next;
      });
      setIsProjectPickerOpen(false);
      void refreshProjectHistory(root);
      await refreshIDEStatus(root);
      return current() && envelope.project;
    } catch (error) {
      if (current()) {
        setProjectPathInput(trimmedPath);
        setIsProjectPickerOpen(true);
        const message = toErrorMessage(error, 'Could not open this project folder.');
        setProjectError(!explicitFolder && /failed to read manifest.*no such file/i.test(message)
          ? 'This folder no longer has a Glowbom project file. Select Open to use the folder again.'
          : message);
      }
      return false;
    } finally {
      if (current()) setIsLoadingProject(false);
    }
  };

  const handleRenameProject = async (newName: string) => {
    const trimmed = newName.trim();
    if (!trimmed) {
      setRenameError('Name cannot be empty.');
      return;
    }
    const trimmedPath = projectPath.trim();
    if (!trimmedPath) return;

    setRenameError(null);
    try {
      const result = await openCodeApi.renameProject(trimmedPath, trimmed);
      if (result.success && result.project) {
        setProjectEnvelope((prev) =>
          prev ? { ...prev, project: result.project } : prev
        );
        // Update project history entry name
        setProjectHistory((prev) =>
          prev.map((entry) =>
            entry.path === trimmedPath ? { ...entry, name: trimmed } : entry
          )
        );
        // Auto-suggest display name and bundle ID when project name changes
        setSettingsDisplayName((prev) => prev ? prev : trimmed);
        setSettingsBundleID((prev) => prev ? prev : suggestBundleID(trimmed));
      } else {
        setRenameError(result.error || 'Failed to rename project.');
      }
    } catch (error) {
      setRenameError(toErrorMessage(error, 'Failed to rename project.'));
    } finally {
      setIsRenamingProject(false);
    }
  };

  const handleSaveProjectSettings = async () => {
    const trimmedPath = projectPath.trim();
    if (!trimmedPath) return;

    setIsSavingSettings(true);
    setSettingsInfo(null);
    setSettingsError(null);

    try {
      const result = await openCodeApi.updateProjectSettings({
        path: trimmedPath,
        bundleID: settingsBundleID,
        displayName: settingsDisplayName,
        buildNumber: settingsBuildNumber,
        version: settingsVersion,
      });
      if (result.success && result.project) {
        setProjectEnvelope((prev) =>
          prev ? { ...prev, project: result.project } : prev
        );
        setSettingsInfo('Settings saved.');
      } else {
        setSettingsError(result.error || 'Failed to save settings.');
      }
    } catch (error) {
      setSettingsError(toErrorMessage(error, 'Failed to save settings.'));
    } finally {
      setIsSavingSettings(false);
    }
  };

  const handleGenerateIcon = async () => {
    const trimmedPath = projectPath.trim();
    const trimmedPrompt = iconPrompt.trim();
    if (!trimmedPath || !trimmedPrompt) {
      setIconError('Enter an icon prompt.');
      return;
    }

    setIsGeneratingIcon(true);
    setIconInfo(null);
    setIconError(null);
    setIconPreview(null);

    try {
      const result = await openCodeApi.generateIcon({
        path: trimmedPath,
        prompt: trimmedPrompt,
        sourceId: imageSource,
        apiKey: readIconApiKeys()[imageSource] || undefined,
        referenceImage: iconReferenceImage || undefined,
      });
      if (result.success) {
        setIconPreview(result.image || null);
        setIconInfo(`Icon generated${result.sourceService ? ` via ${result.sourceService}` : ''}.`);
      } else {
        setIconError(result.error || 'Failed to generate icon.');
      }
    } catch (error) {
      setIconError(toErrorMessage(error, 'Failed to generate icon.'));
    } finally {
      setIsGeneratingIcon(false);
    }
  };

  const openProjectInIDE = async (ide: OpenCodeIDE) => {
    const trimmedPath = projectPath.trim();
    if (!trimmedPath) {
      setIdeOpenError('Load a project first, then choose an IDE.');
      return;
    }

    setOpeningIDE(ide);
    setIdeOpenInfo(null);
    setIdeOpenError(null);

    try {
      const response = await openCodeApi.openProject({
        path: trimmedPath,
        ide,
      });
      if (!response.success) {
        throw new Error(response.error || 'Failed to open project.');
      }

      const action = ideActionFor(ideActions, ide);
      setIdeOpenInfo(`${action?.label || 'Open action'} triggered locally.`);
    } catch (error) {
      setIdeOpenError(toErrorMessage(error, 'Failed to open project locally.'));
    } finally {
      setOpeningIDE(null);
    }
  };

  const connectAuthProvider = async () => {
    setAuthConnectionInfo(null);
    setAuthConnectionError(null);

    if (authProvider !== 'chatgpt') {
      setAuthConnectionError('Selected auth provider is not supported yet.');
      return;
    }

    setIsUpdatingAuthConnection(true);
    let popupWindow: Window | null = null;
    try {
      popupWindow = window.open('', 'glowbom-chatgpt-oauth', 'popup,width=560,height=760');
      if (!popupWindow) {
        throw new Error('Popup blocked. Allow popups for this site and try Connect again.');
      }

      const startResponse = await openCodeApi.startOpenAIOAuth({
        projectPath: projectPath.trim() || undefined,
      });
      if (!startResponse.success || !startResponse.authorizationURL) {
        throw new Error(startResponse.error || 'Failed to start ChatGPT login flow.');
      }

      popupWindow.location.href = startResponse.authorizationURL;
      setAuthConnectionInfo('ChatGPT login opened in a popup. Complete login to finish connection.');

      const timeoutAt = Date.now() + 5 * 60 * 1000;
      while (Date.now() < timeoutAt) {
        const oauthStatus = await openCodeApi.getOpenAIOAuthStatus(startResponse.state);
        if (oauthStatus.phase === 'succeeded') {
          setAuthStatus(oauthStatus.status);
          setAuthConnectionInfo('ChatGPT account connected. You can build with your connected account now.');
          try {
            popupWindow.close();
          } catch {}
          return;
        }
        if (oauthStatus.phase === 'failed') {
          throw new Error(oauthStatus.error || 'ChatGPT login failed.');
        }

        await new Promise<void>((resolve) => {
          window.setTimeout(resolve, 1000);
        });
      }

      throw new Error('Timed out waiting for ChatGPT login completion. Try Connect again.');
    } catch (error) {
      setAuthConnectionError(toErrorMessage(error, 'Failed to connect ChatGPT account.'));
      if (popupWindow && !popupWindow.closed) {
        try {
          popupWindow.close();
        } catch {}
      }
    } finally {
      setIsUpdatingAuthConnection(false);
    }
  };

  const disconnectAuthProvider = async () => {
    setAuthConnectionInfo(null);
    setAuthConnectionError(null);

    setIsUpdatingAuthConnection(true);
    try {
      const response = await openCodeApi.disconnectOpenAIAuth({
        projectPath: projectPath.trim() || undefined,
      });
      if (!response.success) {
        throw new Error(response.error || 'Failed to disconnect auth provider.');
      }

      setAuthStatus(response.status);
      setAuthConnectionInfo('ChatGPT account disconnected for this local OpenCode runtime.');
    } catch (error) {
      setAuthConnectionError(toErrorMessage(error, 'Failed to disconnect ChatGPT account.'));
    } finally {
      setIsUpdatingAuthConnection(false);
    }
  };

  const restoreHistoryEntry = (entry: HistoryViewEntry) => {
    setInstructions(entry.instructions);
    setInstructionAttachments(entry.attachments);
    setInstructionPickerInfo(null);
    setInstructionPickerWarning(null);
    setFormError(null);
    setHistoryInfo(
      `Restored ${formatHistoryTimestamp(entry.timestamp)} with ${historyAttachmentCountLabel(entry.attachments.length)}.`,
    );
    if ((entry.missingAttachmentCount || 0) > 0) {
      setHistoryError(
        `${entry.missingAttachmentCount} archived file${entry.missingAttachmentCount === 1 ? ' is' : 's are'} missing, so only the available context was restored.`,
      );
    } else {
      setHistoryError(null);
    }
    setIsProjectPickerOpen(false);
  };

  const startRefine = async () => {
    const requestPermissionMode = buildPermission.permissionMode;
    if (attachmentBusy.current || refine.isRunning || agentBusyInAnotherProject || startingBuildRef.current || isLoadingProject || isPickingFolder || unappliedFolder) return;
    prepareBuildCompletionSound();
    startingBuildRef.current = true;
    setIsStartingBuild(true);
    setFormError(null);
    const runPath = selectedProjectPath;
    const runRevision = buildScopeRef.current.revision;
    const isCurrentBuild = () => mountedRef.current
      && buildScopeRef.current.path === runPath
      && buildScopeRef.current.revision === runRevision
      && !buildScopeRef.current.running;

    try {
      if (!activeProject || !runPath) {
        setFormError('Open a local project folder before building.');
        setIsProjectPickerOpen(true);
        return;
      }

      const finalInstructions = instructions.trim() || (existingProject ? '' : DEFAULT_BUILD_INSTRUCTIONS);
      const runAttachments = instructionAttachments;
      if (!finalInstructions && !runAttachments.length) {
        setFormError('Describe what you want the agent to do in this folder, or attach a file.');
        document.getElementById('instructions')?.focus();
        return;
      }

      let requestedBuildTargets: string[] = [];
      if (!existingProject) {
        try {
          const currentTargets = await previewRequest(runPath, 'inspect', { requireStackInstructions: true });
          if (!isCurrentBuild()) return;
          const availableIDs = new Set([...ALL_TARGET_IDS, ...currentTargets.map((target) => target.target)]);
          requestedBuildTargets = selectedTargets.filter((id) => availableIDs.has(id));
          if (!requestedBuildTargets.length) {
            setFormError('Choose at least one available build target under Project.');
            setIsProjectPickerOpen(true);
            return;
          }
        } catch (error) {
          if (isCurrentBuild()) setFormError(toErrorMessage(error, 'Could not load the project stack settings.'));
          return;
        }
      }

      const openCodeChoiceMissing = isOpenCodeConfigMode && (
        !!resolvedOpenCodeModelValue || (!isLoadingOpenCodeModels && !openCodeConfigProviders.length && buildModelGroups.length > 0)
      );
      if (!catalogLoading && !agentModelError && !initialPhoneModel && (isCodex || isACP || openCodeChoiceMissing)) {
        setFormError('Choose a connected model beside Build.');
        requestAnimationFrame(() => document.getElementById('build-model-picker')?.focus());
        return;
      }
      if (isCheckingSetup || healthError || health?.healthy === false) {
        setFormError('The selected agent is not ready. Open Settings, refresh the checks, and follow the setup instructions.');
        setIsSettingsOpen(true);
        return;
      }

      const oversizedAttachment = runAttachments.find(
        (attachment) => attachment.sizeBytes > MAX_INSTRUCTION_ATTACHMENT_BYTES,
      );
      if (oversizedAttachment) {
        setFormError(
          `Attachment "${oversizedAttachment.name}" exceeds 40MB (${formatAttachmentSize(oversizedAttachment.sizeBytes)}). Remove it to continue.`,
        );
        return;
      }

      const instructionAttachmentPaths = runAttachments
        .map((attachment) => attachment.path.trim())
        .filter((value, index, values) => value.length > 0 && values.indexOf(value) === index);

      let modelValue = '';
      if (isCLI) {
        if (isCodex || isACP) {
          if (!selectedAgentModel) { setFormError('Connect an agent and choose its model in Settings.'); setIsSettingsOpen(true); return; }
          modelValue = agentRequestModel(agentDriver, selectedAgentModel.id);
        } else modelValue = isClaude ? claudeModel : cursorModel.trim();
      } else if (isOpenCodeConfigMode) {
        modelValue = resolvedOpenCodeModelValue;
        if (isChatOnlyModel(modelValue)) {
          setFormError('This model does not support builds. Choose another model in Settings.');
          return;
        }
      } else {
        const customModelTrimmed = customModel.trim();
        const customModelProvider = inferProviderFromCustomModel(customModelTrimmed);
        const providerForValidation = customModelProvider || selectedProvider;

        if (!providerForValidation && !customModelTrimmed) {
          setFormError('Select an AI model before building.');
          setIsSettingsOpen(true);
          return;
        }

        if (isAuthMode) {
          if (customModelProvider && customModelProvider !== 'openai') {
            setFormError('Auth provider mode currently supports OpenAI models only.');
            setIsSettingsOpen(true);
            return;
          }
          if (!isChatGPTConnected) {
            setFormError('Connect ChatGPT first to build with your connected account.');
            setIsSettingsOpen(true);
            return;
          }
        }

        if (isApiKeyMode && providerForValidation) {
          const providerDef = providerDefinition(providerForValidation);
          if (providerDef?.requiresKey && providerDef.keyField) {
            const requiredValue = providerKeys[providerDef.keyField].trim();
            if (!requiredValue) {
              if (providerDef.id === 'openai') {
                setFormError('OpenAI model selected. Add your OpenAI API key before building.');
              } else {
                setFormError(`${providerDef.label} model selected. Add ${providerDef.keyLabel || 'the provider API key'}.`);
              }
              setIsSettingsOpen(true);
              return;
            }
          }
        }

        modelValue = customModelTrimmed || resolvedSelection?.value || '';
        if (!modelValue) {
          setFormError('Model is required.');
          setIsSettingsOpen(true);
          return;
        }
      }

      setHistoryInfo(null);
      setHistoryError(null);
      setIsProjectPickerOpen(false);
      setIsContextOpen(false);
      setIsSettingsOpen(false);
      setOptimisticHistoryEntry({
        id: `optimistic-${Date.now()}`,
        timestamp: new Date().toISOString(),
        instructions: finalInstructions,
        taskType: 'refine',
        buildTargets: requestedBuildTargets,
        status: 'running',
        outputSummary: '',
        folderName: '',
        missingAttachmentCount: 0,
        attachments: runAttachments.map((attachment) => ({
          path: attachment.path,
          name: attachment.name,
          filename: attachment.name,
          sizeBytes: attachment.sizeBytes,
          mimeType: attachment.mimeType,
          mediaType: inferHistoryAttachmentMediaType(attachment.mimeType, attachment.name),
          relativePath: attachment.path,
        })),
        optimistic: true,
      });

      const voiceSettings = readVoiceSettings();
      const elevenLabsKey = providerKeys.elevenLabsKey.trim() || voiceSettings.elevenLabsKey.trim();
      setSelectedJobID('');
      void localRun.startRefine({
        permissionMode: requestPermissionMode,
        onAccepted: buildPermission.onAccepted,
        agentDriver,
        ...(isACP ? { agentName: selectedAgentModel?.name } : {}),
        ...(isCodex ? { reasoningEffort: selectedCodexReasoningEffort(selectedAgentModel, { [agentModel]: codexReasoning }) } : {}),
        projectPath: runPath,
        instructions: finalInstructions,
        buildTargets: requestedBuildTargets,
        persistCurrentInstructionsToHistory: true,
        instructionAttachmentPaths,
        model: modelValue || undefined,
        openaiAuthMode: effectiveOpenAIAuthMode,
        providerKeys: { ...providerKeys, elevenLabsKey },
        elevenLabsUseSavedKey: !elevenLabsKey && voiceSettings.useSavedKey === true,
        ...buildImageSettings(imageSource as PrototypeImageSource),
      });
      return true;
    } catch (error) {
      if (isCurrentBuild()) setFormError(toErrorMessage(error, 'Could not prepare the project for Build.'));
    } finally {
      startingBuildRef.current = false;
      if (mountedRef.current) setIsStartingBuild(false);
    }
  };

  const submitQuestion = async () => {
    const question = refine.pendingQuestion;
    if (!question) {
      return;
    }

    if (question.questions.length === 0) {
      const custom = simpleCustomAnswer.trim();
      const freeText = simpleAnswerText.trim();
      const selected = simpleSelectedOptions;

      const response = custom ? [custom] : selected.length > 0 ? selected : freeText ? [freeText] : [];
      const answer = response.join(', ');

      await refine.submitQuestion({
        answer,
        answers: response.length > 0 ? [response] : undefined,
      });
      return;
    }

    const answers: string[][] = [];
    const answerByQuestionID: Record<string, string[]> = {};
    const summaryParts: string[] = [];

    for (const item of question.questions) {
      const custom = (nestedCustomById[item.id] || '').trim();
      const selected = nestedSelectionsById[item.id] || [];
      const freeText = (nestedTextById[item.id] || '').trim();

      const response = custom ? [custom] : selected.length > 0 ? selected : freeText ? [freeText] : [];
      answers.push(response);

      if (response.length > 0) {
        answerByQuestionID[item.id] = response;
      }

      summaryParts.push(`Q: ${item.prompt}\nA: ${response.join(', ')}`);
    }

    await refine.submitQuestion({
      answer: summaryParts.join('\n\n').trim(),
      answers,
      answerByQuestionID: Object.keys(answerByQuestionID).length > 0 ? answerByQuestionID : undefined,
    });
  };

  const renderQuestionItem = (item: OpenCodeQuestionItem) => {
    const multi = isMultiSelect(item.prompt, item.inputType);
    const selected = nestedSelectionsById[item.id] || [];

    return (
      <div className="question-item" key={item.id}>
        <p className="question-item-title">{item.prompt}</p>

        {item.options.length > 0 ? (
          <div className="option-list">
            {item.options.map((option) => {
              const isSelected = selected.includes(option.label);

              return (
                <button
                  className={`option-button ${isSelected ? 'selected' : ''}`}
                  key={option.id || option.label}
                  onClick={() => {
                    setNestedSelectionsById((previous) => ({
                      ...previous,
                      [item.id]: toggleSelection(previous[item.id] || [], option.label, multi),
                    }));
                  }}
                  type="button"
                >
                  <span className="option-button-label">{option.label}</span>
                  {option.description ? <span className="option-button-description">{option.description}</span> : null}
                </button>
              );
            })}
          </div>
        ) : null}

        <textarea
          className="input"
          onChange={(event) => {
            setNestedTextById((previous) => ({
              ...previous,
              [item.id]: event.target.value,
            }));
          }}
          placeholder="Answer (optional)"
          rows={2}
          value={nestedTextById[item.id] || ''}
        />

        <input
          className="input"
          onChange={(event) => {
            setNestedCustomById((previous) => ({
              ...previous,
              [item.id]: event.target.value,
            }));
          }}
          placeholder="Custom response override (optional)"
          type="text"
          value={nestedCustomById[item.id] || ''}
        />
      </div>
    );
  };

  const renderConsoleLine = (line: string, index: number, isPartial: boolean) => {
    const normalized = line || ' ';
    const heading = parseConsoleHeading(normalized);
    const sharedClassName = `console-line${isPartial ? ' partial' : ''}`;

    if (heading) {
      return (
        <p className={`${sharedClassName} console-heading heading-${heading.level}`} key={`${index}-${line}`}>
          {heading.text}
        </p>
      );
    }

    if (lineLooksLikeMarkdown(normalized)) {
      const markdownHTML = parseConsoleMarkdown(normalized);
      if (markdownHTML) {
        return (
          <p
            className={`${sharedClassName} console-markdown`}
            dangerouslySetInnerHTML={{ __html: markdownHTML || '&nbsp;' }}
            key={`${index}-${line}`}
          />
        );
      }
    }

    return (
      <pre className={sharedClassName} key={`${index}-${line}`}>
        {normalized}
      </pre>
    );
  };

  const renderHistoryEntryCard = (entry: HistoryViewEntry) => {
    const attachments = entry.attachments || [];
    const missingAttachmentCount = entry.missingAttachmentCount || 0;
    const rawStatus = (entry.status || 'failed').toLowerCase();
    const statusKey = rawStatus in RUN_STATUS_LABEL ? rawStatus : 'idle';
    const statusLabel = RUN_STATUS_LABEL[statusKey] || 'Saved';

    const itemContent = (
      <>
        <div className="run-history-item-head">
          <div className="run-history-item-title">
            {entry.optimistic ? (
              <span aria-hidden="true" className="history-spinner" />
            ) : (
              <span>{formatHistoryTimestamp(entry.timestamp)}</span>
            )}
          </div>
          <span className={`run-status status-${statusKey}`}>{statusLabel}</span>
        </div>

        <p className="run-history-item-instructions">
          {compactHistoryText(
            entry.instructions,
            180,
            entry.attachments.length > 0 ? 'Saved files only.' : 'No saved instructions.',
          )}
        </p>

        {entry.outputSummary ? (
          <p className="run-history-item-summary">{compactHistoryText(entry.outputSummary, 220, '')}</p>
        ) : null}

        <div className="run-history-item-meta">
          <span>{historyAttachmentCountLabel(attachments.length)}</span>
          {missingAttachmentCount > 0 ? (
            <span>
              {missingAttachmentCount} missing file{missingAttachmentCount === 1 ? '' : 's'}
            </span>
          ) : null}
          {!entry.optimistic && entry.folderName ? <span>{entry.folderName}</span> : null}
        </div>

        {attachments.length > 0 ? (
          <div className="run-history-item-attachments">
            {attachments.slice(0, 3).map((attachment) => (
              <span className="history-attachment-chip" key={`${entry.id}-${attachment.path}`}>
                {attachment.name}
              </span>
            ))}
            {attachments.length > 3 ? (
              <span className="history-attachment-chip">+{attachments.length - 3} more</span>
            ) : null}
          </div>
        ) : null}
      </>
    );

    if (entry.optimistic) {
      return (
        <div className="run-history-item optimistic" key={entry.id}>
          {itemContent}
        </div>
      );
    }

    return (
      <button
        className="run-history-item"
        key={entry.id || `${entry.folderName}-${entry.timestamp}`}
        onClick={() => restoreHistoryEntry(entry)}
        type="button"
      >
        {itemContent}
      </button>
    );
  };

  const renderProjectLaunchButton = (
    ide: OpenCodeIDE,
    label: string,
    action: OpenCodeProjectIDEAction | undefined,
  ) => {
    const isOpening = openingIDE === ide;
    const isDisabled = !action?.available || openingIDE !== null;
    const title = action?.available ? `Open in ${label}` : `${label} unavailable`;

    return (
      <button
        aria-label={isOpening ? `Opening in ${label}` : title}
        className={`project-launch-button ${isOpening ? 'opening' : ''}`}
        disabled={isDisabled}
        key={ide}
        onClick={() => {
          void openProjectInIDE(ide);
        }}
        title={title}
        type="button"
      >
        {isOpening ? <span aria-hidden="true" className="history-spinner toolbar-spinner" /> : <IDEQuickActionIcon ide={ide} />}
        <span className="sr-only">{label}</span>
      </button>
    );
  };

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="topbar-inner">
          <a className="topbar-logo" href="https://glowbom.com" rel="noreferrer" target="_blank">
            <img alt="Glowbom" src={topbarLogoSrc} />
            <span className="topbar-product">OSS</span>
          </a>
          <nav className="topbar-links" aria-label="Main navigation">
            <button className="button secondary" type="button" onClick={() => setShowLive(true)}>Buzz</button>
            <button className="button secondary topbar-phone" type="button" aria-label="Connect phone" aria-haspopup="dialog" title="Connect phone" onClick={() => setShowPhone(true)}>
              <svg aria-hidden="true" width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round">
                <rect x="6" y="2" width="12" height="20" rx="3" /><path d="M10 5h4m-3 14h2" />
              </svg>
              Phone
            </button>
            <a href="https://glowbom.com/docs/" rel="noreferrer" target="_blank">Docs</a>
          </nav>
          <div className="workspace-preferences">
            <AppearancePicker {...appearance} />
          </div>
        </div>
      </header>

      <main className="page"
        onDragOver={event => {
          if (!event.dataTransfer.types.includes('Files')) return;
          event.preventDefault();
          event.dataTransfer.dropEffect = fileDropBusy || checkingZip ? 'none' : 'copy';
          setIsDraggingFiles(!fileDropBusy && !checkingZip);
        }}
        onDragLeave={event => { if (!(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget))) setIsDraggingFiles(false); }}
        onDrop={event => {
          if (!event.dataTransfer.types.includes('Files')) return;
          event.preventDefault();
          setIsDraggingFiles(false);
          void receiveProjectFiles(Array.from(event.dataTransfer.files));
        }}>
        <header className="brand-header brand-header-minimal">
          <div className="brand-copy">
            <h1>Agent Orchestrator</h1>
            <p>Run coding agents on your project.</p>
          </div>
        </header>

        <section className="card composer-card">
          <div className="composer-toolbar">
            <div className="composer-toolbar-primary">
              <button
                className={`composer-chip-button ${activeProject ? 'has-value' : ''} ${isProjectPickerOpen ? 'active' : ''}`}
                disabled={refine.isRunning || isLoadingProject || isPickingFolder || isPickingInstructionFiles}
                onClick={toggleProjectPicker}
                ref={projectButton}
                type="button"
              >
                <span className="composer-chip-label">Project</span>
                <span className="composer-chip-value">{projectButtonLabel}</span>
              </button>

              {activeProject ? (
                <div className="project-launch-strip" role="group" aria-label="Open project in apps">
                  <StackOpenMenu projectPath={selectedProjectPath} projectName={activeProject.name} disabled={isLoadingProject} />
                  {renderProjectLaunchButton('xcode', 'Xcode', xcodeAction)}
                  {renderProjectLaunchButton('android-studio', 'Android Studio', androidStudioAction)}
                  {previewProjectPath && <button className="button secondary tiny" type="button" aria-expanded={isPreviewOpen} onClick={() => setIsPreviewOpen((open) => !open)}>Preview</button>}
                </div>
              ) : null}
            </div>

            <div className="row composer-toolbar-actions">
              <button
                className={`composer-chip-button ${attachmentCount > 0 ? 'has-value' : ''} ${isContextOpen ? 'active' : ''}`}
                disabled={refine.isRunning || isPickingInstructionFiles}
                onClick={() => { if (attachmentCount) toggleContextPanel(); else { setIsContextOpen(true); void pickInstructionFiles(); } }}
                aria-label={attachmentCount ? `Attachments (${attachmentCount})` : 'Attach files'}
                title={refine.isRunning ? 'Attachments are unavailable while building' : 'Attach files'}
                aria-expanded={isContextOpen}
                type="button"
              >
                <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true"><path d="m8 13 7-7a3 3 0 0 1 4 4l-9 9a5 5 0 0 1-7-7l9-9a7 7 0 0 1 10 10l-9 9" /></svg>
                {attachmentCount > 0 ? <span>{attachmentCount}</span> : null}
              </button>
              <button
                className={`composer-chip-button ${systemNeedsAttention ? 'attention' : ''} ${isSettingsOpen ? 'active' : ''}`}
                disabled={refine.isRunning}
                onClick={toggleSettingsPanel}
                type="button"
              >
                <span className="composer-chip-value">Settings</span>
              </button>
            </div>
          </div>

          {isProjectPickerOpen ? (
            <div className="composer-popover">
              <div className="composer-popover-header">
                <strong>Project</strong>
                {activeProject || selectedProjectPath ? (
                  <button className="button secondary tiny" onClick={clearProjectSelection} type="button">
                    Clear
                  </button>
                ) : null}
              </div>

              <div className="row compact">
                <input
                  className="input"
                  id="projectPath"
                  aria-label="Project folder path"
                  aria-describedby="project-folder-help"
                  disabled={isLoadingProject || isPickingFolder}
                  onChange={(event) => {
                    setProjectPathInput(event.target.value);
                    setFormError(null);
                    setProjectError(null);
                    setFolderPickerWarning(null);
                    setFolderPickerInfo(null);
                  }}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter' && !isLoadingProject && !refine.isRunning) {
                      event.preventDefault();
                      void loadProject(event.currentTarget.value, true);
                    }
                  }}
                  placeholder="/absolute/path/to/project"
                  value={projectPathInput}
                />
                <button
                  className="button secondary"
                  disabled={refine.isRunning || isPickingFolder || isLoadingProject}
                  onClick={() => canOpenTypedFolder ? void loadProject(projectPathInput, true) : void openFolderPicker()}
                  type="button"
                >
                  {isPickingFolder ? 'Choosing...' : isLoadingProject ? 'Opening...' : canOpenTypedFolder ? 'Open' : 'Choose'}
                </button>
                <button className="button secondary" type="button" disabled={fileDropBusy || checkingZip}
                  onClick={() => zipPicker.current?.click()}>Import ZIP</button>
                <input ref={zipPicker} type="file" hidden accept=".zip,application/zip,application/x-zip-compressed"
                  aria-label="Choose a Glowbom project ZIP" onChange={event => {
                    const files = Array.from(event.currentTarget.files || []);
                    event.currentTarget.value = '';
                    void receiveProjectFiles(files, true);
                  }} />
              </div>

              <p className="meta" id="project-folder-help">Choose a software project or an empty folder. Glowbom adds a <code>glowbom.json</code> file if needed.</p>
              {folderPickerInfo ? <p className="meta ok">{folderPickerInfo}</p> : null}
              {folderPickerWarning ? <p className="meta warn" role="alert">{folderPickerWarning}</p> : null}
              {projectError ? <p className="error-inline" role="alert">{projectError}</p> : null}

              {activeProject ? (
                <div className="project-summary compact-project-summary">
                  <div className="project-summary-header">
                    <div className="project-heading">
                      {isRenamingProject ? (
                        <div className="project-rename-row">
                          <input
                            className="project-rename-input"
                            type="text"
                            value={renameValue}
                            onChange={(e) => setRenameValue(e.target.value)}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter') void handleRenameProject(renameValue);
                              if (e.key === 'Escape') { setIsRenamingProject(false); setRenameError(null); }
                            }}
                            autoFocus
                          />
                          <button
                            className="button secondary tiny"
                            onClick={() => void handleRenameProject(renameValue)}
                            type="button"
                          >
                            Save
                          </button>
                          <button
                            className="button secondary tiny"
                            onClick={() => { setIsRenamingProject(false); setRenameError(null); }}
                            type="button"
                          >
                            Cancel
                          </button>
                        </div>
                      ) : (
                        <div className="project-name-row">
                          <strong>{activeProject.name}</strong>
                          <button
                            className="button secondary tiny"
                            onClick={() => { setRenameValue(activeProject.name); setIsRenamingProject(true); setRenameError(null); }}
                            type="button"
                            title="Rename project"
                          >
                            Rename
                          </button>
                        </div>
                      )}
                      {renameError ? <p className="error-inline">{renameError}</p> : null}
                      <span className="meta">
                        {existingProject ? 'Project folder' : `v${activeProject.version} · ${targetRows.length} target${targetRows.length === 1 ? '' : 's'}`}
                      </span>
                    </div>
                  </div>
                  <p className="meta project-path-meta">{selectedProjectPath}</p>

                  <details className="project-tools-disclosure">
                    <summary>Tools</summary>
                    <div className="project-ide-tools">
                      <div className="card-title-row">
                        <strong>Open</strong>
                        <button
                          className="button secondary tiny"
                          disabled={isLoadingIdeStatus}
                          onClick={() => void refreshIDEStatus(projectPath)}
                          type="button"
                        >
                          {isLoadingIdeStatus ? 'Scanning...' : 'Refresh'}
                        </button>
                      </div>

                      <div className="row">
                        <button
                          className="button secondary"
                          disabled={!finderAction?.available || openingIDE !== null}
                          onClick={() => {
                            void openProjectInIDE('finder');
                          }}
                          type="button"
                        >
                          {openingIDE === 'finder' ? 'Opening...' : 'Folder'}
                        </button>
                        <button
                          className="button secondary"
                          disabled={!xcodeAction?.available || openingIDE !== null}
                          onClick={() => {
                            void openProjectInIDE('xcode');
                          }}
                          type="button"
                        >
                          {openingIDE === 'xcode' ? 'Opening...' : 'Xcode'}
                        </button>
                        <button
                          className="button secondary"
                          disabled={!androidStudioAction?.available || openingIDE !== null}
                          onClick={() => {
                            void openProjectInIDE('android-studio');
                          }}
                          type="button"
                        >
                          {openingIDE === 'android-studio' ? 'Opening...' : 'Android Studio'}
                        </button>
                        <button
                          className="button secondary"
                          disabled={!vscodeAction?.available || openingIDE !== null}
                          onClick={() => {
                            void openProjectInIDE('vscode');
                          }}
                          type="button"
                        >
                          {openingIDE === 'vscode' ? 'Opening...' : 'VS Code'}
                        </button>
                      </div>

                      {ideStatusError ? <p className="error-inline">{ideStatusError}</p> : null}
                      {ideOpenInfo ? <p className="meta ok">{ideOpenInfo}</p> : null}
                      {ideOpenError ? <p className="error-inline">{ideOpenError}</p> : null}
                    </div>
                  </details>

                  <details className="project-tools-disclosure">
                    <summary>Project Settings</summary>
                    <div className="project-settings-grid">
                      <label className="field-label-inline">
                        <span>Display Name</span>
                        <input
                          className="input"
                          disabled={refine.isRunning || isSavingSettings}
                          onChange={(e) => setSettingsDisplayName(e.target.value)}
                          placeholder="My App"
                          value={settingsDisplayName}
                        />
                      </label>
                      <label className="field-label-inline">
                        <span>Bundle ID</span>
                        <input
                          className="input"
                          disabled={refine.isRunning || isSavingSettings}
                          onChange={(e) => setSettingsBundleID(e.target.value)}
                          placeholder="app.glowbom.myapp"
                          value={settingsBundleID}
                        />
                      </label>
                      <label className="field-label-inline">
                        <span>Version</span>
                        <input
                          className="input"
                          disabled={refine.isRunning || isSavingSettings}
                          onChange={(e) => setSettingsVersion(e.target.value)}
                          placeholder="1.0"
                          value={settingsVersion}
                        />
                      </label>
                      <label className="field-label-inline">
                        <span>Build Number</span>
                        <input
                          className="input"
                          disabled={refine.isRunning || isSavingSettings}
                          onChange={(e) => setSettingsBuildNumber(e.target.value)}
                          placeholder="1"
                          value={settingsBuildNumber}
                        />
                      </label>
                      <div className="row">
                        <button
                          className="button"
                          disabled={refine.isRunning || isSavingSettings}
                          onClick={() => void handleSaveProjectSettings()}
                          type="button"
                        >
                          {isSavingSettings ? 'Saving...' : 'Save Settings'}
                        </button>
                      </div>
                      {settingsInfo ? <p className="meta ok">{settingsInfo}</p> : null}
                      {settingsError ? <p className="error-inline">{settingsError}</p> : null}

                      <div className="icon-section">
                        <strong>App Icon</strong>
                        <div className="icon-row">
                          {iconPreview ? (
                            <img className="icon-preview" src={iconPreview} alt="App icon" />
                          ) : (
                            <div className="icon-preview icon-placeholder">No icon</div>
                          )}
                          {iconReferenceImage ? (
                            <div className="icon-ref-wrapper">
                              <img className="icon-ref-preview" src={iconReferenceImage} alt="Reference" />
                              <button
                                className="icon-ref-clear"
                                onClick={() => setIconReferenceImage(null)}
                                type="button"
                                title="Remove reference image"
                              >
                                &times;
                              </button>
                              <span className="meta">Reference</span>
                            </div>
                          ) : null}
                        </div>
                        {isGeneratingIcon ? (
                          <div className="icon-progress">
                            <div className="icon-progress-bar" />
                            <span className="meta">Generating icon...</span>
                          </div>
                        ) : null}
                        <input
                          className="input"
                          disabled={refine.isRunning || isGeneratingIcon}
                          onChange={(e) => setIconPrompt(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') void handleGenerateIcon();
                          }}
                          placeholder="Describe your app icon..."
                          value={iconPrompt}
                        />
                        <div className="row">
                          <button
                            className="button"
                            disabled={refine.isRunning || isGeneratingIcon || !iconPrompt.trim()}
                            onClick={() => void handleGenerateIcon()}
                            type="button"
                          >
                            {isGeneratingIcon ? 'Generating...' : 'Generate Icon'}
                          </button>
                          <label className="button secondary" style={{ cursor: refine.isRunning || isGeneratingIcon ? 'not-allowed' : 'pointer' }}>
                            {iconReferenceImage ? 'Change Ref' : 'Add Reference'}
                            <input
                              type="file"
                              accept="image/*"
                              style={{ display: 'none' }}
                              disabled={refine.isRunning || isGeneratingIcon}
                              onChange={(e) => {
                                const file = e.target.files?.[0];
                                if (!file) return;
                                const reader = new FileReader();
                                reader.onload = () => {
                                  setIconReferenceImage(reader.result as string);
                                };
                                reader.readAsDataURL(file);
                                e.target.value = '';
                              }}
                            />
                          </label>
                        </div>
                        {iconInfo ? <p className="meta ok">{iconInfo}</p> : null}
                        {iconError ? <p className="error-inline">{iconError}</p> : null}
                      </div>
                    </div>
                  </details>

                  <div className="project-history-section">
                    <div className="card-title-row">
                      <strong>History</strong>
                      <button
                        className="button secondary tiny"
                        disabled={isLoadingHistory || !selectedProjectPath || !activeProject}
                        onClick={() => {
                          void refreshProjectHistory(selectedProjectPath);
                        }}
                        type="button"
                      >
                        {isLoadingHistory ? 'Refreshing...' : 'Refresh'}
                      </button>
                    </div>

                    {historyError ? <p className="error-inline">{historyError}</p> : null}

                    {historyEntries.length === 0 ? (
                      <div className="empty-inline-state compact-empty-state">
                        <strong>{isLoadingHistory ? 'Loading history...' : 'No history yet'}</strong>
                        <p className="meta">Build once and Glowbom OSS will archive the prompt and attached files here.</p>
                      </div>
                    ) : (
                      <div className="run-history-list project-history-list">
                        {historyEntries.slice(0, 5).map((entry) => renderHistoryEntryCard(entry))}
                        {historyEntries.length > 5 && <button className="button secondary tiny" type="button" onClick={() => {
                          setIsProjectPickerOpen(false);
                          document.getElementById('project-build-history')?.focus();
                        }}>View build history</button>}
                      </div>
                    )}
                  </div>
                </div>
              ) : null}

              {projectPicker.choices.length > 0 ? (
                <div className="history-list project-selector-list">
                  {projectPicker.choices.map((entry) => {
                    const isCurrent = entry.path === selectedProjectPath;
                    return (
                      <button
                        className={`history-item ${isCurrent ? 'current' : ''}`}
                        key={entry.path}
                        onClick={() => {
                          setProjectPathInput(entry.path);
                          void loadProject(entry.path);
                        }}
                        type="button"
                      >
                        <span className="history-item-title">{entry.name}</span>
                        <span className="history-item-meta">{entry.path}</span>
                      </button>
                    );
                  })}
                </div>
              ) : null}
            </div>
          ) : null}

          {isContextOpen ? (
            <div className="composer-popover">
              <div className="composer-popover-header">
                <strong>Attachments</strong>
                <div className="row">
                  <button
                    className="button secondary tiny"
                    disabled={refine.isRunning || isPickingInstructionFiles}
                    onClick={() => {
                      void pickInstructionFiles();
                    }}
                    type="button"
                  >
                    {isPickingInstructionFiles ? 'Choosing...' : 'Add files'}
                  </button>
                  <button
                    className="button secondary tiny"
                    disabled={refine.isRunning || instructionAttachments.length === 0}
                    onClick={() => {
                      setInstructionAttachments([]);
                      setInstructionPickerInfo(null);
                      setInstructionPickerWarning(null);
                    }}
                    type="button"
                  >
                    Clear
                  </button>
                </div>
              </div>

              {instructionPickerInfo ? <p className="meta ok">{instructionPickerInfo}</p> : null}
              {instructionPickerWarning ? <p className="meta warn">{instructionPickerWarning}</p> : null}

              {instructionAttachments.length > 0 ? (
                <ul className="attachment-list">
                  {instructionAttachments.map((attachment) => {
                    const oversize = attachment.sizeBytes > MAX_INSTRUCTION_ATTACHMENT_BYTES;
                    return (
                      <li className={`attachment-item ${oversize ? 'oversize' : ''}`} key={attachment.path}>
                        <div className="attachment-item-copy">
                          <span className="attachment-name">{attachment.name}</span>
                          <span className="attachment-meta">
                            {formatAttachmentSize(attachment.sizeBytes)}
                            {attachment.mimeType ? ` · ${attachment.mimeType}` : ''}
                          </span>
                        </div>
                        <button
                          className="button secondary tiny"
                          disabled={refine.isRunning}
                          onClick={() => {
                            setInstructionAttachments((previous) => previous.filter((item) => item.path !== attachment.path));
                          }}
                          type="button"
                        >
                          Remove
                        </button>
                      </li>
                    );
                  })}
                </ul>
              ) : (
                <p className="meta">No files.</p>
              )}
            </div>
          ) : null}

          {isSettingsOpen ? (
            <div className="composer-popover settings-popover">
              <div className="composer-popover-header">
                <strong>Settings</strong>
                <button
                  className="button secondary tiny"
                  disabled={isCheckingSetup || refine.isRunning}
                  onClick={() => { setCatalogVersion(version => version + 1); void refreshSetup(); }}
                  type="button"
                >
                  {isCheckingSetup ? 'Checking...' : 'Refresh'}
                </button>
              </div>

              <div className="summary-pill-row">
                <span
                  className={`summary-pill ${
                    systemNeedsAttention ? 'tone-warning' : health?.healthy ? 'tone-success' : 'tone-neutral'
                  }`}
                >
                  {systemStatusSummary}
                </span>
                <span className={`summary-pill ${isAuthMode && !authProviderConnected ? 'tone-warning' : 'tone-neutral'}`}>
                  {agentStatusSummary}
                </span>
                <span className={`summary-pill ${selectedImageProviderHasKey ? 'tone-success' : 'tone-warning'}`}>
                  Images: {imageProviderStatusSummary}
                </span>
              </div>

              {(agentModelError || openCodeNotice) && <p className="meta warn" role="status">{agentModelError || openCodeNotice}</p>}
              <label className="field-label" htmlFor="agentDriver">Coding agent</label>
              <select className="input" id="agentDriver" value={agentDriver}
                disabled={isStartingBuild || anyRunning}
                onChange={event => {
                  const driver = event.target.value as BuildAgent;
                  const options = agentModels(connectedModels, driver);
                  const selected = driver === 'opencode' ? selectedOpenCodeModel
                    : driver === 'cursor' ? 'cursor/' + (cursorModel || 'auto')
                    : driver === 'claude-code' ? 'claude-code/' + claudeModel
                    : options.find(model => model.id === agentModel)?.id || options.find(model => model.isDefault)?.id || options[0]?.id;
                  if (selected) chooseBuildModel(selected);
                  else { setAgentDriver(driver); projectBuildModel.save('', ''); }
                }}>
                <option value="opencode">OpenCode</option>
                <option value="cursor">Cursor</option>
                <option value="claude-code">Claude Code</option>
                <option value="codex">Codex</option>
                <option value="acp">ACP connection</option>
              </select>
              {isCodex || isACP ? (
                <div>
                  <fieldset disabled={refine.isRunning} style={{ border: 0, padding: 0, margin: 0 }}>{isCodex ? <CodexSettings /> : <ACPSettings />}</fieldset>
                  <label className="field-label" htmlFor="connectedAgentModel">{isACP ? 'ACP connection' : 'Codex model'}</label>
                  <select className="input" id="connectedAgentModel" disabled={refine.isRunning || !availableAgentModels.length} value={agentModel} onChange={event => { if (event.target.value) chooseBuildModel(event.target.value); }}>
                    <option value="">Choose a connected {isACP ? 'agent' : 'model'}</option>
                    {availableAgentModels.map(model => <option key={model.id} value={model.id}>{model.name}</option>)}
                  </select>
                  {isCodex && <CodexReasoningPicker model={selectedAgentModel} value={codexReasoning} disabled={refine.isRunning} onChange={setCodexReasoning} />}
                </div>
              ) : isClaude ? (
                <div>
                  <p className="meta">Install Claude Code and run <code>claude auth login</code> on this computer, then refresh. Uses your Claude Code account.</p>
                  <label className="field-label" htmlFor="claudeModel">Claude Code model</label>
                  <select className="input" id="claudeModel" value={claudeModel} disabled={refine.isRunning} onChange={event => chooseBuildModel('claude-code/' + event.target.value)}>
                    <option value="default">Default</option><option value="sonnet">Sonnet</option><option value="opus">Opus</option><option value="haiku">Haiku</option>
                  </select>
                  <p className="meta">Model availability depends on your Claude Code account. Automatic project media generation is unavailable with Claude Code.</p>
                </div>
              ) : isCursor ? (
                <div>
                  <p className="meta">Install Cursor CLI and run <code>cursor-agent login</code> on this computer, then refresh. Uses your Cursor account.</p>
                  <label className="field-label" htmlFor="cursorModel">Cursor model (optional)</label>
                  <input className="input" id="cursorModel" value={cursorModel}
                    disabled={refine.isRunning} placeholder="Cursor default"
                    onChange={(event) => setCursorModel(event.target.value)}
                    onBlur={event => chooseBuildModel('cursor/' + (event.target.value.trim().replace(/^cursor\//, '') || 'auto'))} />
                  <p className="meta">Use a model from <code>cursor-agent models</code>, or leave blank for the default.</p>
                  <p className="meta">Build lets Cursor edit files and run commands without individual confirmations, using your local Cursor permissions. Automatic project media generation is unavailable with Cursor.</p>
                </div>
              ) : (<>
              <div className="field-grid">
                <div>
                  <label className="field-label" htmlFor="credentialMode">
                    AI access
                  </label>
                  <select
                    className="input"
                    disabled={refine.isRunning}
                    id="credentialMode"
                    onChange={(event) => setCredentialMode(event.target.value as CredentialMode)}
                    value={credentialMode}
                  >
                    {/* OpenCode keeps connected provider credentials on this computer. */}
                    <option value="opencode-config">OpenCode setup</option>
                  </select>
                </div>

                {isAuthMode ? (
                  <div>
                    <label className="field-label" htmlFor="authProvider">
                      Account
                    </label>
                    <select
                      className="input"
                      disabled={refine.isRunning || isUpdatingAuthConnection}
                      id="authProvider"
                      onChange={(event) => {
                        setAuthProvider(event.target.value as AuthProviderID);
                        setAuthConnectionInfo(null);
                        setAuthConnectionError(null);
                      }}
                      value={authProvider}
                    >
                      <option value="chatgpt">ChatGPT</option>
                    </select>
                  </div>
                ) : null}
              </div>

              <div className="field-grid">
                <div>
                  <label className="field-label" htmlFor="modelPreset">Model</label>
                  {isOpenCodeConfigMode ? (
                    <select
                      className="input"
                      disabled={refine.isRunning || isLoadingOpenCodeModels}
                      id="modelPreset"
                      onChange={event => chooseBuildModel(event.target.value)}
                      value={selectedOpenCodeModel}
                    >
                      <option value={OPENCODE_RECOMMENDED_MODEL_VALUE}>
                        {recommendedOpenCodeModel?.fullLabel || 'Recommended OpenCode model'}
                      </option>
                      <option value={OPENCODE_DEFAULT_MODEL_VALUE}>OpenCode default</option>
                      {openCodeConfigProviders.map((provider) => (
                        <optgroup key={provider.id} label={modelProviderName(provider.id, provider.displayName || provider.id)}>
                          {provider.models.map((model) => (
                            <option key={`${provider.id}-${model.id}`} value={`${provider.id}/${model.id}`}>
                              {model.displayName || model.id}
                            </option>
                          ))}
                        </optgroup>
                      ))}
                    </select>
                  ) : (
                    <select
                      className="input"
                      disabled={refine.isRunning || allOptionValues.length === 0}
                      id="modelPreset"
                      onChange={(event) => setSelectedModelOption(event.target.value)}
                      value={selectedModelOption}
                    >
                      {visibleModelGroups.map((group) => (
                        <optgroup key={group.provider.id} label={group.provider.label}>
                          {group.models.map((model) => {
                            const value = encodeModelOptionValue(group.provider.id, model.id);
                            return (
                              <option key={`${group.provider.id}-${model.id}`} value={value}>
                                {model.label}
                              </option>
                            );
                          })}
                        </optgroup>
                      ))}
                    </select>
                  )}
                </div>

                {!isOpenCodeConfigMode ? (
                  <div>
                    <label className="field-label" htmlFor="customModel">
                      Custom
                    </label>
                    <input
                      className="input"
                      disabled={refine.isRunning}
                      id="customModel"
                      onChange={(event) => setCustomModel(event.target.value)}
                      placeholder="provider/model"
                      value={customModel}
                    />
                  </div>
                ) : null}
              </div>

              </>)}

              <section className="image-generation-settings" aria-labelledby="imageGenerationHeading">
                <div className="settings-section-heading">
                  <strong id="imageGenerationHeading">Image Generation</strong>
                  <span className="meta">Used for app icons and agent asset review.</span>
                </div>

                <PrototypeImageSettings context="assets" sourceId={imageSource as PrototypeImageSource} apiKey="" disabled={refine.isRunning && !refine.pendingMediaApproval} onSourceChange={setImageSource} onKeyChange={() => {}} showKeyInput={false} onSourcesChange={setImageSources} />

                <div className="field-grid image-provider-keys-grid">
                  {IMAGE_PROVIDERS.map((provider) => {
                    const isActive = provider.source === imageSource;
                    return (
                      <label className={`provider-key-item ${isActive ? 'active' : ''}`} key={provider.id}>
                        <span className="field-label">{provider.keyLabel}</span>
                        <input
                          className="input"
                          disabled={refine.isRunning && !refine.pendingMediaApproval}
                          onChange={(event) => updateImageProviderKey(provider.keyField, event.target.value)}
                          placeholder={provider.keyPlaceholder}
                          type="password"
                          value={imageProviderKeys[provider.keyField]}
                        />
                      </label>
                    );
                  })}
                </div>
                <span className="meta">Keys stay in this browser and are sent only to the local backend when used.</span>
              </section>

              {isAuthMode ? (
                <div className={`auth-connection-card ${authProviderConnected ? 'connected' : 'disconnected'}`}>
                  <strong>{authProviderConnected ? 'ChatGPT connected' : 'ChatGPT not connected'}</strong>
                  <span className="meta">Credential: {formatCredentialType(authStatus?.openaiCredentialType)}</span>
                  <div className="row">
                    {authProviderConnected ? (
                      <button
                        className="button secondary"
                        disabled={refine.isRunning || isUpdatingAuthConnection}
                        onClick={() => {
                          void disconnectAuthProvider();
                        }}
                        type="button"
                      >
                        {isUpdatingAuthConnection ? 'Disconnecting...' : 'Disconnect'}
                      </button>
                    ) : (
                      <button
                        className="button"
                        disabled={refine.isRunning || isUpdatingAuthConnection}
                        onClick={() => {
                          void connectAuthProvider();
                        }}
                        type="button"
                      >
                        {isUpdatingAuthConnection ? 'Connecting...' : 'Connect'}
                      </button>
                    )}
                  </div>
                  {authConnectionInfo ? <p className="meta ok">{authConnectionInfo}</p> : null}
                  {authConnectionError ? <p className="error-inline">{authConnectionError}</p> : null}
                </div>
              ) : null}

              {isApiKeyMode ? (
                <div className="field-grid">
                  <div>
                    <label className="field-label" htmlFor="openaiKey">
                      OpenAI key
                    </label>
                    <input
                      className="input"
                      disabled={refine.isRunning}
                      id="openaiKey"
                      onChange={(event) => updateProviderKey('openaiKey', event.target.value)}
                      placeholder="sk-..."
                      type="password"
                      value={providerKeys.openaiKey}
                    />
                  </div>
                </div>
              ) : null}

              {isApiKeyMode ? (
                <details className="provider-keys">
                  <summary>Other keys</summary>
                  <div className="field-grid provider-keys-grid">
                    {MODEL_PROVIDERS.filter((provider) => provider.keyField && provider.id !== 'openai').map((provider) => {
                      const keyField = provider.keyField!;
                      const isActive = provider.id === selectedProvider;

                      return (
                        <label className={`provider-key-item ${isActive ? 'active' : ''}`} key={provider.id}>
                          <span className="field-label">{provider.keyLabel || provider.label}</span>
                          <input
                            className="input"
                            disabled={refine.isRunning}
                            onChange={(event) => updateProviderKey(keyField, event.target.value)}
                            placeholder={`${provider.label} key`}
                            type="password"
                            value={providerKeys[keyField]}
                          />
                        </label>
                      );
                    })}
                    <label className="provider-key-item">
                      <span className="field-label">ElevenLabs API Key</span>
                      <input
                        className="input"
                        disabled={refine.isRunning}
                        onChange={(event) => updateProviderKey('elevenLabsKey', event.target.value)}
                        placeholder="ElevenLabs key"
                        type="password"
                        value={providerKeys.elevenLabsKey}
                      />
                    </label>
                  </div>
                </details>
              ) : null}

              <div className="status-grid">
                <div className="status-tile">
                  <span className="status-label">Agent connection</span>
                  <strong className={health?.healthy ? 'ok' : health ? 'warn' : ''}>{setupStatusText}</strong>
                  {health?.server ? <span className="meta">{health.server}</span> : null}
                  {health?.hint ? <span className="meta">{health.hint}</span> : null}
                  {healthError ? <span className="error-inline">{healthError}</span> : null}
                </div>

                {!isCLI ? <div className="status-tile">
                  <span className="status-label">Agent server</span>
                  <strong className={authStatus?.serverRunning ? 'ok' : authStatus ? 'warn' : ''}>
                    {authStatus ? (authStatus.serverRunning ? 'Running' : 'Stopped') : 'Checking...'}
                  </strong>
                  <span className="meta">Auth: {formatAuthMode(authStatus?.cachedGlowbomAuthMode)}</span>
                  {authError ? <span className="error-inline">{authError}</span> : null}
                </div> : null}
              </div>

              {isLoadingOpenAIModels ? <p className="meta">Loading OpenAI models...</p> : null}
              {openAIModelsInfo ? <p className="meta ok">{openAIModelsInfo}</p> : null}
              {openAIModelsWarning ? <p className="meta warn">{openAIModelsWarning}</p> : null}
              {isLoadingOpenCodeModels ? <p className="meta">Loading OpenCode models...</p> : null}
              {openCodeModelsInfo ? <p className="meta ok">{openCodeModelsInfo}</p> : null}
              {openCodeModelsWarning ? <p className="meta warn">{openCodeModelsWarning}</p> : null}
            </div>
          ) : null}

          {checkingZip && <div className="row" role="status"><span>Checking project ZIP…</span>
            <button className="button secondary tiny" type="button" onClick={() => {
              zipCheck.current?.abort(); zipCheck.current = null; setCheckingZip(false);
            }}>Cancel</button></div>}
          <div className={`composer-input-wrap ${isDraggingFiles ? 'is-dragging' : ''}`}>
            {isDraggingFiles ? <div className="composer-drop-hint">Drop a project ZIP to import, or files to attach</div> : null}
            {refine.isRunning ? (
              <div className="run-history-item optimistic current-build-request">
                <div className="run-history-item-title">{!staleActivity && <span className="history-spinner" aria-hidden="true" />}
                  {staleActivity ? 'Last known build activity' : shownJob?.source === 'phone' ? 'Building from phone' : 'Current build'}
                </div>
                <div className="row">
                  <p role="status" className="run-history-item-summary">{staleActivity ? projectBuilds.error : progress.current}</p>
                  {!staleActivity && pendingAction && <button type="button" className="button secondary tiny" aria-controls={pendingAction.panel}
                    onClick={() => document.getElementById(pendingAction.panel)?.focus()}>{pendingAction.label}</button>}
                </div>
                {staleActivity && <p className="meta">Last update · {progress.current}</p>}
                {(refine.request || shownJob?.instructions) && <p className="build-submitted-prompt">{refine.request || shownJob?.instructions}</p>}
                {submittedModel && <p className="meta">{submittedModel}</p>}
                {submittedFiles.length > 0 && <div className="run-history-item-attachments" aria-label="Submitted files">
                  {submittedFiles.map((name, index) => <span className="history-attachment-chip" key={index}>{name}</span>)}
                </div>}
              </div>
            ) : (
              <textarea
                className="input minimal-input"
                disabled={refine.isRunning}
                id="instructions"
                onChange={(event) => {
                  setInstructions(event.target.value);
                  setFormError(null);
                }}
                placeholder={existingProject ? 'What should the agent do in this folder?' : 'What should Glowbom build? Drop screenshots or files here.'}
                rows={7}
                value={instructions}
              />
            )}
          </div>

          {activeProject && !existingProject && <div className="composer-build-targets">
            <span className="meta">Build targets</span>
            <div className="chip-list" role="group" aria-label="Build targets">
              {refine.isRunning
                ? submittedTargets.length
                  ? submittedTargets.map(id => <span className="chip" key={id}>{buildTargets.find(target => target.id === id)?.label || id}</span>)
                  : <span className="meta">Project defaults</span>
                : buildTargets.map(target => (
                  <label className={`chip chip-selectable ${selectedBuildTargets.includes(target.id) ? '' : 'chip-deselected'}`} key={target.id}>
                    <input type="checkbox" checked={selectedBuildTargets.includes(target.id)} onChange={() => toggleTarget(target.id)} />
                    {target.label}
                  </label>
                ))}
            </div>
          </div>}

          {!refine.isRunning && <BuildPermissionControl driver={agentDriver} checked={buildPermission.allowAll} onChange={buildPermission.setAllowAll} disabled={isStartingBuild} />}
          {refine.isRunning && refine.permissionMode === 'all' && <p className="meta-text" role="status"><strong>Allow all for this build is active.</strong> {allBuildPermissionScope}</p>}
          {formError ? <p className="error-inline composer-error" role="alert">{formError}</p> : null}
          {agentBusyInAnotherProject && <p className="meta">This agent is building another project.</p>}
          {!formError && projectError && !isProjectPickerOpen ? <p className="error-inline composer-error">{projectError}</p> : null}
          {!isProjectPickerOpen && historyError ? <p className="error-inline composer-error">{historyError}</p> : null}
          {!isProjectPickerOpen && historyInfo ? <p className="meta ok composer-note">{historyInfo}</p> : null}

          <div className="composer-footer minimal-composer-footer">
            <div className="composer-footer-copy">
              {refine.summary ? <p className="summary-text">{refine.summary}</p> : null}
              {refine === localRun && refine.hasSession && !refine.isRunning ? (
                <label className="toggle-label">
                  <input
                    type="checkbox"
                    checked={refine.continueSession}
                    onChange={(event) => refine.setContinueSession(event.target.checked)}
                  />
                  Continue last session
                </label>
              ) : !refine.summary ? (
                <p className="meta minimal-meta">
                  {activeProject ? projectButtonLabel : 'Choose a project'}
                </p>
              ) : null}
            </div>
            <div className="row composer-actions">
              <span className={`run-status status-${refine.status}`}>{staleActivity && refine.isRunning ? 'Updates paused' : refine.isAwaitingInput ? 'Waiting for input' : RUN_STATUS_LABEL[refine.status]}</span>
              {!refine.isRunning && <BuildModelPicker groups={buildModelGroups} value={selectedCatalogID} loading={catalogLoading}
                currentLabel={selectedCatalogID || !isOpenCodeConfigMode ? agentStatusSummary : 'Choose a model'}
                onRefresh={() => setCatalogVersion(version => version + 1)} error={agentModelError || openCodeNotice}
                disabled={anyRunning || isStartingBuild} onChange={chooseBuildModel}
                onSettings={() => { setIsProjectPickerOpen(false); setIsContextOpen(false); setIsSettingsOpen(true); requestAnimationFrame(() => document.getElementById('agentDriver')?.focus()); }} />}
              <button
                className="button"
                disabled={refine.isRunning || agentBusyInAnotherProject || refine.isSubmittingInput || unappliedFolder || isLoadingProject || isPickingFolder || isPickingInstructionFiles || isStartingBuild}
                onClick={() => {
                  void startRefine();
                }}
                type="button"
              >
                Build
              </button>
              <button className="button danger" disabled={!refine.isRunning || refine.isStopping} onClick={refine.stopRun} type="button">
                {refine.isStopping ? 'Stopping…' : 'Stop'}
              </button>
            </div>
            {projectBuildModel.error && <p className="meta warn" role="status">{projectBuildModel.error}</p>}
          </div>
        </section>

        {previewProjectPath ? (
          <ProjectPreview key={`preview-${previewProjectPath}`} projectPath={previewProjectPath} runStatus={refine.status} runId={refine.projectPath === previewProjectPath ? refine.runId : undefined} hidden={!isPreviewOpen} onShow={() => setIsPreviewOpen(true)} onTargetsChange={handlePreviewTargets} onStackAdded={handleStackAdded} />
        ) : null}

        <section className="card activity-card" id="build-activity" tabIndex={-1}>
          <div className="card-title-row">
            <div>
              <h2>Activity</h2>
              <p className="meta">Logs, follow-up questions, permissions, and media approvals show up here while Glowbom OSS works.</p>
            </div>
            <label className="checkbox-row">
              <input
                checked={autoScrollEnabled}
                onChange={(event) => setAutoScrollEnabled(event.target.checked)}
                type="checkbox"
              />
              Auto-scroll
            </label>
          </div>

          {refine.error ? <p className="error-inline">{refine.error}</p> : null}
          {projectBuilds.error && !(staleActivity && refine.isRunning) && <p className="error-inline" role="status">{projectBuilds.error}</p>}

          <div className="console" onScroll={onConsoleScroll} ref={consoleRef}>
            {runLogs.length === 0 ? (
              <p className="placeholder">{refine.isRunning ? progress.current : refine.summary || 'Ready. Choose a project folder, describe the work, and click Build.'}</p>
            ) : (
              runLogs.map((line, index) =>
                renderConsoleLine(line, index, index === runLogs.length - 1 && !!refine.partialLine),
              )
            )}
          </div>

          {refine.changedFiles.length > 0 ? (
            <details className="changed-files">
              <summary>Changed files ({refine.changedFiles.length})</summary>
              <ul>
                {refine.changedFiles.slice(0, 200).map((filePath) => (
                  <li key={filePath}>{filePath}</li>
                ))}
              </ul>
            </details>
          ) : null}

          {refine.pendingQuestion ? (
          <div className="input-panel" id="build-question" tabIndex={-1}>
            <h3>Agent needs input</h3>
            <p>{refine.pendingQuestion.prompt}</p>

            {refine.pendingQuestion.questions.length > 0 ? (
              <div className="question-list">{refine.pendingQuestion.questions.map(renderQuestionItem)}</div>
            ) : (
              <div className="question-item">
                {refine.pendingQuestion.options.length > 0 ? (
                  <div className="option-list">
                    {refine.pendingQuestion.options.map((option) => {
                      const multi = isMultiSelect(refine.pendingQuestion?.prompt || '');
                      const selected = simpleSelectedOptions.includes(option.label);

                      return (
                        <button
                          className={`option-button ${selected ? 'selected' : ''}`}
                          key={option.id || option.label}
                          onClick={() => {
                            setSimpleSelectedOptions((previous) =>
                              toggleSelection(previous, option.label, multi),
                            );
                          }}
                          type="button"
                        >
                          <span className="option-button-label">{option.label}</span>
                          {option.description ? (
                            <span className="option-button-description">{option.description}</span>
                          ) : null}
                        </button>
                      );
                    })}
                  </div>
                ) : null}

                <textarea
                  className="input"
                  onChange={(event) => setSimpleAnswerText(event.target.value)}
                  placeholder="Your answer"
                  rows={3}
                  value={simpleAnswerText}
                />

                <input
                  className="input"
                  onChange={(event) => setSimpleCustomAnswer(event.target.value)}
                  placeholder="Custom response override (optional)"
                  type="text"
                  value={simpleCustomAnswer}
                />
              </div>
            )}

            <div className="row">
              <button
                className="button"
                disabled={refine.isSubmittingInput}
                onClick={() => {
                  void submitQuestion();
                }}
              >
                {refine.isSubmittingInput ? 'Sending...' : 'Send'}
              </button>
              <button
                className="button secondary"
                disabled={refine.isSubmittingInput}
                onClick={() => {
                  void refine.submitQuestion({ answer: '' });
                }}
              >
                Dismiss
              </button>
            </div>
          </div>
        ) : null}

          {refine.pendingPermission && (
            <BuildPermissionPrompt id="build-permission" permission={refine.pendingPermission} busy={refine.isSubmittingInput} onRespond={refine.respondToPermission} />
          )}

          {refine.pendingMediaApproval ? (
            <div className="input-panel" id="build-media" tabIndex={-1}>
              <MediaApprovalEditor key={refine.pendingMediaApproval.id} approval={refine.pendingMediaApproval} busy={refine.isSubmittingInput} error={refine.error} onRespond={refine.respondToMediaApproval} />
            </div>
          ) : null}

        </section>
        {projectPath && <ProjectBuildHistory key={`history-${projectPath}`} jobs={projectBuilds.jobs} stale={!!projectBuilds.error} archive={historyEntries}
          busy={refine.isRunning || isStartingBuild} loading={isLoadingHistory} error={historyError}
          onRetry={() => { void refreshProjectHistory(projectPath); }} onRestore={entry => {
            restoreHistoryEntry(entry);
            document.getElementById('instructions')?.focus();
          }}
          onView={job => {
            setSelectedJobID(job.id);
            document.getElementById('build-activity')?.focus();
          }} />}
      </main>
      {archive && <ProjectImportDialog archive={archive} blocked={anyRunning || isStartingBuild}
        onClose={() => {
          setArchive(null);
          requestAnimationFrame(() => { if (document.activeElement === document.body) projectButton.current?.focus(); });
        }}
        onOpen={async project => Boolean(await loadProject(project.path))} />}
      {showPhone && <PhoneConnectionDialog project={phoneProject} model={initialPhoneModel}
        modelLabel={initialPhoneModel === OPENCODE_DEFAULT_MODEL_VALUE ? 'the OpenCode default' : modelAttributionLabel(connectedModels.find(model => model.id === initialPhoneModel), initialPhoneModel)}
        onSharedWithoutModel={projectBuildModel.onSharedWithoutModel}
        onClose={() => setShowPhone(false)}
        onChooseProject={() => {
          setShowPhone(false);
          setIsContextOpen(false);
          setIsSettingsOpen(false);
          setIsProjectPickerOpen(true);
          window.requestAnimationFrame(() => document.getElementById('projectPath')?.focus());
        }}
      />}
      {showLive && <GlowbomLiveSettings elevenLabsKey={providerKeys.elevenLabsKey} onClose={() => setShowLive(false)} />}
    </div>
  );
}
