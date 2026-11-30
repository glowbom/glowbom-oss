export type ModelConnectionType = 'account' | 'api-key' | 'local';
export type ModelConnection = { route: 'opencode' | 'direct'; type?: ModelConnectionType };
type ModelDisplay = { provider: string; name: string; connection?: ModelConnection };

// Display names never replace provider IDs used for sign-in or requests.
const providers: Record<string, { name: string; viaOpenCode?: boolean; direct?: boolean }> = {
  opencode: { name: 'OpenCode Console' },
  'opencode-go': { name: 'OpenCode Go' },
  openai: { name: 'OpenAI', viaOpenCode: true },
  'claude-agent': { name: 'Claude Code', viaOpenCode: true },
  anthropic: { name: 'Anthropic', viaOpenCode: true },
  xai: { name: 'SpaceXSI', viaOpenCode: true },
  codex: { name: 'Codex', direct: true },
  'claude-code': { name: 'Claude Code' },
  cursor: { name: 'Cursor' },
  'glowbom-ollama': { name: 'Ollama' },
};

function connectionName(providerID: string): string {
  const provider = Object.hasOwn(providers, providerID) ? providers[providerID] : undefined;
  return provider ? `${provider.name}${provider.viaOpenCode ? ' via OpenCode' : provider.direct ? ' (direct)' : ''}` : '';
}

export function modelProviderDisplayName(provider: string): string {
  const name = provider.trim();
  if (name.toLowerCase() === 'xai') return providers.xai!.name;
  if (name.toLowerCase() === 'default / opencode') return providers.opencode!.name;
  const localName = /^(Ollama|LM Studio)\s*\((?:local|this computer)\)$/i.exec(name);
  if (localName) return localName[1]!.toLowerCase() === 'ollama' ? 'Ollama' : 'LM Studio';
  return name;
}

export function modelProviderName(providerID: string, fallback = providerID): string {
  return (Object.hasOwn(providers, providerID) ? providers[providerID]?.name : '') || modelProviderDisplayName(fallback);
}

export function modelConnectionLabel(id: string, provider = '', connection?: ModelConnection): string {
  const slash = id.indexOf('/');
  const providerID = slash > 0 ? id.slice(0, slash) : '';
  const name = modelProviderName(providerID, provider || providerID);
  if (connection?.route === 'opencode') {
    return providerID === 'opencode' || providerID === 'opencode-go' ? name : name ? `${name} via OpenCode` : '';
  }
  if (connection?.route === 'direct') {
    const legacy = Object.hasOwn(providers, providerID) ? providers[providerID] : undefined;
    return legacy?.direct || legacy?.viaOpenCode ? `${name} (direct)` : name;
  }
  return connectionName(providerID) || modelProviderDisplayName(provider) || modelProviderDisplayName(providerID);
}

export function modelAttributionLabel(model: ModelDisplay | undefined, id: string): string {
  return (model ? `${modelConnectionLabel(id, model.provider, model.connection)} · ${model.name}` : id).trim().slice(0, 160);
}

const connectionTypes: Record<ModelConnectionType, string> = { account: 'Account', 'api-key': 'API key', local: 'Local' };

export function modelConnectionTypeLabel(type?: ModelConnectionType): string {
  return type && Object.hasOwn(connectionTypes, type) ? connectionTypes[type] : '';
}

export function modelGroupDisplayLabel(label: string, type?: ModelConnectionType): string {
  return [label, modelConnectionTypeLabel(type)].filter(Boolean).join(' · ');
}
