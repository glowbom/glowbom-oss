import { OPENCODE_DEFAULT_MODEL_VALUE } from './opencode-model-recommendation';
import { codexModelID, isACPModel, isChatOnlyModel, isClaudeCodeModel, isCodexModel, isCursorModel, type ChatModel } from './chat';
import { modelConnectionLabel, modelConnectionTypeLabel, type ModelConnectionType } from './model-display';

export type BuildAgent = 'opencode' | 'cursor' | 'claude-code' | 'codex' | 'acp';

export interface BuildModelGroup {
  label: string;
  connectionType?: ModelConnectionType;
  models: ChatModel[];
}

export function recordedBuildModel(model?: string, driver?: string): string {
  if (model === OPENCODE_DEFAULT_MODEL_VALUE || (!model && driver === 'opencode')) return 'OpenCode default';
  if (model?.startsWith('opencode/') || model?.startsWith('opencode-go/')) {
    return `${modelConnectionLabel(model)} · ${model.slice(model.indexOf('/') + 1)}`;
  }
  return model || '';
}

export function modelBuildAgent(id: string): BuildAgent {
  if (id.startsWith('cursor/')) return 'cursor';
  if (id.startsWith('claude-code/')) return 'claude-code';
  if (id.startsWith('codex/')) return 'codex';
  if (id.startsWith('acp/')) return 'acp';
  return 'opencode';
}

export function buildPickerGroups(catalog: ChatModel[]): BuildModelGroup[] {
  const groups: BuildModelGroup[] = [];
  for (const model of catalog) {
    const driver = modelBuildAgent(model.id);
    if (isChatOnlyModel(model.id) || (model.build === false && driver !== 'cursor')) continue;
    if (driver === 'cursor' && !isCursorModel(model.id) || driver === 'codex' && !isCodexModel(model.id) ||
        driver === 'acp' && !isACPModel(model.id) || driver === 'claude-code' && !isClaudeCodeModel(model.id)) continue;
    const label = modelConnectionLabel(model.id, model.provider, model.connection) || 'Other';
    const type = model.connection?.type;
    const connectionType = modelConnectionTypeLabel(type) ? type : undefined;
    const group = groups.find(group => group.label === label && group.connectionType === connectionType);
    if (group) group.models.push(model);
    else groups.push({ label, connectionType, models: [model] });
  }
  return groups.sort((left, right) => left.label.localeCompare(right.label));
}

export function agentModels(models: ChatModel[], driver: BuildAgent): ChatModel[] {
  return models.filter(model => model.build !== false && (driver === 'codex' ? isCodexModel(model.id) : driver === 'acp' ? isACPModel(model.id) : false));
}

export function agentRequestModel(driver: BuildAgent, id: string): string {
  if (driver === 'codex') return codexModelID(id);
  if (driver === 'acp' && isACPModel(id)) return id;
  return '';
}

// A phone can use only models available to the backend without the browser's keys.
export function phoneBuildModel(
  driver: BuildAgent,
  catalog: ChatModel[],
  selection: { cursor: string; claude: string; agent?: string; openCode?: string },
): string {
  let id = selection.agent;
  if (driver === 'opencode') {
    id = selection.openCode;
    if (id === '' && catalog.some(model => modelBuildAgent(model.id) === 'opencode' && model.build !== false && !isChatOnlyModel(model.id))) {
      return OPENCODE_DEFAULT_MODEL_VALUE;
    }
    // On the phone these namespaces select a different build driver.
    if (id && /^(cursor|codex|claude-code|acp)\//.test(id)) return '';
  }
  if (driver === 'claude-code') id = 'claude-code/' + selection.claude;
  if (driver === 'cursor') id = 'cursor/' + (selection.cursor.trim().replace(/^cursor\//, '') || 'auto');
  const connected = catalog.find(model => model.id === id);
  // Cursor's CLI catalog predates its build flag. The backend treats its entries as buildable.
  return connected && (driver === 'cursor' || connected.build !== false) ? connected.id : '';
}
