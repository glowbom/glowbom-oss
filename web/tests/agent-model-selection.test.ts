import { expect, test } from 'bun:test';
import { agentModels, agentRequestModel, buildPickerGroups, phoneBuildModel, recordedBuildModel } from '../src/lib/agent-model-selection';
import type { ChatModel } from '../src/lib/chat';
import { modelAttributionLabel } from '../src/lib/model-display';
import { MODEL_PROVIDERS } from '../src/lib/model-catalog';

test('a build that used the configured OpenCode default keeps a visible model label', () => {
  expect(recordedBuildModel('', 'opencode')).toBe('OpenCode default');
  expect(recordedBuildModel('codex/example', 'codex')).toBe('codex/example');
  expect(recordedBuildModel('opencode-go/example', 'opencode')).toBe('OpenCode Go · example');
  expect(recordedBuildModel('opencode/example', 'opencode')).toBe('OpenCode Console · example');
  expect(recordedBuildModel(undefined, undefined)).toBe('');
});

const models: ChatModel[] = [
  { id: 'codex/build-model', name: 'Codex model', provider: 'Codex', images: true },
  { id: 'codex/chat-only', name: 'Chat only', provider: 'Codex', images: true, build: false },
  { id: 'acp/acp-2', name: 'Configured agent', provider: 'ACP', images: false, build: true },
  { id: 'acp/acp-4', name: 'Invalid connection', provider: 'ACP', images: false, build: true },
  { id: 'openai/build-model', name: 'Provider model', provider: 'OpenAI', images: true },
];

test('each agent picker contains only its build-capable connected models', () => {
  expect(agentModels(models, 'codex').map(model => model.id)).toEqual(['codex/build-model']);
  expect(agentModels(models, 'acp').map(model => model.id)).toEqual(['acp/acp-2']);
  expect(agentModels(models, 'opencode')).toEqual([]);
});

test('build requests strip the Codex namespace and retain the ACP connection namespace', () => {
  expect(agentRequestModel('codex', 'codex/build-model')).toBe('build-model');
  expect(agentRequestModel('acp', 'acp/acp-2')).toBe('acp/acp-2');
  expect(agentRequestModel('codex', 'openai/build-model')).toBe('');
  expect(agentRequestModel('acp', 'acp/acp-4')).toBe('');
  expect(agentRequestModel('acp', '')).toBe('');
});

test('phone pairing carries only a connected build model and retains its agent identity', () => {
  const selection = { agent: 'codex/build-model', openCode: 'openai/build-model', claude: 'sonnet', cursor: '' };
  const catalog = [...models,
    { id: 'claude-code/sonnet', name: 'Sonnet', provider: 'Claude Code', images: false, build: true },
    { id: 'cursor/auto', name: 'Auto', provider: 'Cursor', images: false, build: false },
  ];
  expect(phoneBuildModel('opencode', catalog, selection)).toBe('openai/build-model');
  expect(phoneBuildModel('claude-code', catalog, selection)).toBe('claude-code/sonnet');
  expect(phoneBuildModel('cursor', catalog, selection)).toBe('cursor/auto');
  expect(phoneBuildModel('codex', catalog, selection)).toBe('codex/build-model');
  expect(phoneBuildModel('acp', catalog, { ...selection, agent: 'acp/acp-2' })).toBe('acp/acp-2');
  expect(phoneBuildModel('codex', catalog, { ...selection, agent: 'codex/chat-only' })).toBe('');
  expect(phoneBuildModel('cursor', catalog, { ...selection, cursor: 'unavailable' })).toBe('');
  expect(phoneBuildModel('opencode', catalog, { ...selection, openCode: 'openai/browser-key-only' })).toBe('');
  expect(phoneBuildModel('opencode', catalog, { ...selection, openCode: 'codex/build-model' })).toBe('');
});


test('the build picker groups connected builders by agent and the native OpenCode default requires an available provider', () => {
  const cursor = { id: 'cursor/auto', name: 'Auto', provider: 'Cursor', images: true, build: false };
  const catalog = [...models, cursor, { id: 'apple-intelligence/local', name: 'Chat', provider: 'Apple', images: false }];
  const groups = buildPickerGroups(catalog);
  expect(groups.map(group => group.label)).toEqual(['ACP', 'Codex (direct)', 'Cursor', 'OpenAI via OpenCode']);
  expect(groups.find(group => group.label === 'ACP')?.models.map(model => model.id)).toEqual(['acp/acp-2']);
  const native = { openCode: '', cursor: '', claude: '' };
  expect(phoneBuildModel('opencode', catalog, native)).toBe('__opencode_default__');
  expect(phoneBuildModel('opencode', [cursor], native)).toBe('');
  expect(phoneBuildModel('opencode', catalog, { ...native, openCode: 'openai/missing' })).toBe('');
});

test('Console and Go retain separate connections when the same model appears in both', () => {
  const base: ChatModel = { id: 'opencode/shared', name: 'Shared', provider: 'OpenCode Zen', images: false, connection: { route: 'opencode', type: 'api-key' } };
  const go: ChatModel = { ...base, id: 'opencode-go/shared', connection: { route: 'opencode', type: 'account' } };
  const groups = buildPickerGroups([go, base, { ...go, id: 'opencode-go/older', connection: undefined }]);
  expect(groups.map(group => [group.label, group.connectionType, group.models.map(m => m.id)])).toEqual([
    ['OpenCode Console', 'api-key', ['opencode/shared']],
    ['OpenCode Go', 'account', ['opencode-go/shared']],
    ['OpenCode Go', undefined, ['opencode-go/older']],
  ]);
  for (const model of [go, base]) {
    expect(phoneBuildModel('opencode', [go, base], { openCode: model.id, cursor: '', claude: '' })).toBe(model.id);
  }
  expect(modelAttributionLabel(go, go.id)).toBe('OpenCode Go · Shared');
  expect(MODEL_PROVIDERS.find(provider => provider.id === 'opencode')).toMatchObject({ label: 'OpenCode Console', keyField: 'opencodeZenKey' });
});
