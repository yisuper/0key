export interface ModelRef {
  key_id: string
  model_id: string
}

export interface ModelItem {
  id: string
  protocols: string[]
  context_window?: number
  max_tokens?: number
  reasoning?: boolean
  input?: string[]
  enabled: boolean
  user_overrides?: Record<string, boolean>
}

export interface KeyItem {
  id: string
  name: string
  group?: string
  secret_ref: string
  last4: string
  models: ModelItem[]
  disabled?: boolean
}

export interface ProviderIcon {
  data_url?: string
  text?: string
  color?: string
}

export interface ProviderItem {
  id: string
  name: string
  url: string
  icon?: ProviderIcon
  keys: KeyItem[]
  is_new?: boolean
  disabled?: boolean
}

export interface AgentItem {
  id: string
  name: string
  type: string
  config_path?: string
  config_path_display?: string
  config_dir?: string
  profile?: string
  source?: string
  managed: boolean
  hidden?: boolean
  default_model?: ModelRef
  models?: ModelRef[]
  model_order?: ModelRef[]
  hidden_models?: ModelRef[]
  dismissed_warnings?: string[]
  tier_map?: Record<string, ModelRef>
  default_model_display?: string
  default_model_group?: string
  allowed_protocols: string[]
  gateway_key_masked?: string
  issues_count: number
  can_delete?: boolean
}

export interface DoctorIssue {
  severity: 'error' | 'warning'
  code: string
  message: string
  fix?: string
}

export interface DoctorReport {
  agent_id: string
  agent_name: string
  type: string
  issues: DoctorIssue[]
}

export interface ActivityEntry {
  id: number
  timestamp: string
  agent_id: string
  agent_name: string
  model: string
  provider_name?: string
  key_name?: string
  protocol: string
  status_code: number
  latency_ms: number
  input_tokens?: number
  output_tokens?: number
  cache_read_tokens?: number
  cache_write_tokens?: number
  error?: string
}

export interface HistoryEntry {
  id: string
  timestamp: string
  agent_id: string
  agent_name: string
  action: string
  summary?: string
  files: { path: string; existed: boolean }[]
}

export interface BackupSettings {
  app_backup_retain_count: number
  agent_backup_enabled: boolean
  agent_backup_retain_count: number
}

export type RestoreScope = 'all' | 'providers' | 'agents'

export interface AppBackupEntry {
  id: string
  timestamp: string
  os?: string
  home_dir?: string
  summary: string
  providers: number
  keys: number
  models: number
  agents: number
  include_keys: boolean
}

export interface BackupsOverview {
  settings: BackupSettings
  data_dir: string
  app_backups_dir: string
  agent_backups_dir: string
  app_backups: AppBackupEntry[]
  agent_backups: HistoryEntry[]
  allow_key_access: boolean
  current_os?: string
  current_home_dir?: string
}

export interface StatusResponse {
  home_dir?: string
  app?: {
    version: string
    os: string
    arch: string
    config_dir?: string
    backup_dir?: string
  }
  gateway: {
    running: boolean
    port: number
    health?: {
      pid: number
      port: number
      uptime_sec: number
      stats: {
        today_requests: number
        today_errors: number
        error_rate: number
        p50_latency_ms: number
      }
    }
  }
  settings: {
    gateway_port: number
    gateway_disabled: boolean
    show_gateway_page: boolean
    lite_mode_idle_mins?: number
    appearance?: 'auto' | 'light' | 'dark'
    language?: string
    proxy_enabled?: boolean
    proxy_url?: string
    proxy_username?: string
    proxy_has_password?: boolean
    system_proxy_prompt_muted?: boolean
    system_proxy?: { url: string; username?: string; source: string } | null
    launch_at_login?: boolean
    catalog_synced_at?: string
  }
  capabilities: {
    is_desktop: boolean
    allow_key_access: boolean
    owns_gateway?: boolean
  }
  vault?: {
    initialized: boolean
    unlocked: boolean
    needs_setup: boolean
    kdf?: string
    iterations?: number
    memory_kib?: number
    parallelism?: number
  }
}

export class APIError extends Error {
  status: number
  code?: string
  hint?: string
  data?: Record<string, unknown>
  constructor(status: number, message: string, code?: string, hint?: string, data?: Record<string, unknown>) {
    super(message)
    this.status = status
    this.code = code
    this.hint = hint
    this.data = data
  }
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
    ...init,
  })
  const text = await res.text()
  const data = text ? JSON.parse(text) : {}
  if (!res.ok) {
    throw new APIError(res.status, data.error || res.statusText, data.code, data.hint, data)
  }
  return data as T
}

export interface ExtensionBrowserStatus {
  browser: string
  installed: boolean
  manifest_path: string
  launcher_path?: string
  allowed_origins?: string[]
  error?: string
}

export interface ExtensionStatus {
  host_name: string
  supported_browsers: string[]
  browsers: ExtensionBrowserStatus[]
  paired_count: number
}

export interface ExtensionImportNotice {
  provider_name: string
  key_name?: string
  key_group?: string
  key_merged?: boolean
  models_added?: number
  models_total?: number
  batch_count?: number
}

export const api = {
  login: (key: string) => req<{ ok: boolean }>('/0key/auth/login', { method: 'POST', body: JSON.stringify({ key }) }),
  status: () => req<StatusResponse>('/0key/api/status'),
  detectSystemProxy: () =>
    req<{ detected: boolean; url?: string; username?: string; source?: string }>('/0key/api/proxy/system'),
  updateSettings: (body: Partial<StatusResponse['settings']> & { proxy_password?: string }) =>
    req('/0key/api/settings', { method: 'PATCH', body: JSON.stringify(body) }),
  syncCatalog: () =>
    req<{ catalog_size: number; updated_models: number; synced_at: string }>('/0key/api/catalog/sync', { method: 'POST' }),

  providers: () => req<{ providers: ProviderItem[] }>('/0key/api/providers'),
  addProvider: (name: string, url: string) =>
    req<{ provider: ProviderItem; upgraded_to_https?: boolean }>('/0key/api/providers', {
      method: 'POST',
      body: JSON.stringify({ name, url }),
    }),
  importProvider: (body: { text?: string; url?: string; key?: string; name?: string; key_name?: string; group?: string }) =>
    req<{
      provider: ProviderItem
      key: KeyItem
      provider_merged: boolean
      key_merged: boolean
      models_added: number
      models_total: number
    }>('/0key/api/providers/import', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateProvider: (
    id: string,
    body: { name?: string; disabled?: boolean; icon?: ProviderIcon; clear_icon?: boolean; fetch_favicon?: boolean },
  ) =>
    req<ProviderItem>(`/0key/api/providers/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  reorderProviders: (ids: string[]) =>
    req('/0key/api/providers/reorder', { method: 'PUT', body: JSON.stringify({ ids }) }),
  deleteProvider: (id: string) => req(`/0key/api/providers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  syncProvider: (id: string) =>
    req<{ provider: ProviderItem; results: { key_id: string; key_name: string; status: number; models: number; error?: string }[] }>(
      `/0key/api/providers/${encodeURIComponent(id)}/sync`,
      { method: 'POST' },
    ),
  addKey: (provId: string, name: string, group: string, secret: string) =>
    req<{ key: KeyItem; sync_error?: string }>(`/0key/api/providers/${encodeURIComponent(provId)}/keys`, {
      method: 'POST',
      body: JSON.stringify({ name, group, secret }),
    }),
  reorderKeys: (provId: string, ids: string[]) =>
    req(`/0key/api/providers/${encodeURIComponent(provId)}/keys/reorder`, {
      method: 'PUT',
      body: JSON.stringify({ ids }),
    }),
  deleteKey: (provId: string, keyId: string) =>
    req(`/0key/api/providers/${encodeURIComponent(provId)}/keys/${encodeURIComponent(keyId)}`, { method: 'DELETE' }),
  updateKey: (keyId: string, body: { name?: string; group?: string; disabled?: boolean }) =>
    req<KeyItem>(`/0key/api/keys/${encodeURIComponent(keyId)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  syncKey: (keyId: string) =>
    req<{ key: KeyItem; models: number }>(`/0key/api/keys/${encodeURIComponent(keyId)}/sync`, { method: 'POST' }),
  testModel: (keyId: string, modelId: string, protocol?: string) =>
    req<{ ok: boolean; protocol: string; status_code: number; latency_ms: number; error?: string }>(
      `/0key/api/keys/${encodeURIComponent(keyId)}/test-model`,
      { method: 'POST', body: JSON.stringify({ model_id: modelId, protocol }) },
    ),
  getKeySecret: (keyId: string) => req<{ secret: string }>(`/0key/api/keys/${encodeURIComponent(keyId)}/secret`),
  updateKeyModels: (keyId: string, body: { enable?: string[]; disable?: string[]; protocols?: Record<string, string[]> }) =>
    req<KeyItem>(`/0key/api/keys/${encodeURIComponent(keyId)}/models`, { method: 'PATCH', body: JSON.stringify(body) }),
  updateModelMeta: (
    keyId: string,
    body: {
      model_id: string
      context_window?: number
      max_tokens?: number
      reasoning?: boolean
      input?: string[]
      protocols?: string[]
      reset_fields?: string[]
    },
  ) => req<ModelItem>(`/0key/api/keys/${encodeURIComponent(keyId)}/model-meta`, { method: 'PATCH', body: JSON.stringify(body) }),

  agents: () => req<{ agents: AgentItem[] }>('/0key/api/agents'),
  reorderAgents: (ids: string[]) =>
    req('/0key/api/agents/reorder', { method: 'PUT', body: JSON.stringify({ ids }) }),
  scanAgents: () =>
    req<{ added?: AgentItem[]; moved?: unknown[] }>('/0key/api/agents/scan', { method: 'POST' }),
  addAgent: (body: { type: string; name: string; profile?: string; config_path?: string; protocols?: string[] }) =>
    req<AgentItem>('/0key/api/agents', { method: 'POST', body: JSON.stringify(body) }),
  updateAgent: (id: string, body: Record<string, unknown>) =>
    req<{ agent: AgentItem; apply_result?: { backup_id?: string; needs_restart?: boolean; effect_hint?: string } }>(
      `/0key/api/agents/${encodeURIComponent(id)}`,
      { method: 'PATCH', body: JSON.stringify(body) },
    ),
  deleteAgent: (id: string) => req(`/0key/api/agents/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  mergeModels: (dstId: string, sourceId: string) =>
    req<{ agent: AgentItem; added: number; skipped: number; apply_result?: { backup_id?: string; needs_restart?: boolean; effect_hint?: string } }>(
      `/0key/api/agents/${encodeURIComponent(dstId)}/merge-models`,
      { method: 'POST', body: JSON.stringify({ source_id: sourceId }) },
    ),
  getAgentGatewayKey: (id: string) => req<{ gateway_key: string }>(`/0key/api/agents/${encodeURIComponent(id)}/gateway-key`),
  rotateAgentGatewayKey: (id: string) => req<{ gateway_key_masked: string }>(`/0key/api/agents/${encodeURIComponent(id)}/rotate-key`, { method: 'POST' }),
  doctorAgent: (id: string) => req<DoctorReport>(`/0key/api/agents/${encodeURIComponent(id)}/doctor`),

  history: (agentId?: string) => req<{ history: HistoryEntry[] }>(`/0key/api/history${agentId ? `?agent=${encodeURIComponent(agentId)}` : ''}`),
  restoreHistory: (id: string) => req(`/0key/api/history/${encodeURIComponent(id)}/restore`, { method: 'POST' }),
  deleteHistory: (id: string) => req<{ deleted: boolean }>(`/0key/api/history/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  deleteAllHistory: (agentId: string) =>
    req<{ deleted: number }>(`/0key/api/history?agent=${encodeURIComponent(agentId)}`, { method: 'DELETE' }),

  backups: (agentId?: string) =>
    req<BackupsOverview>(`/0key/api/backups${agentId ? `?agent=${encodeURIComponent(agentId)}` : ''}`),
  updateBackupSettings: (body: Partial<BackupSettings>) =>
    req<{ settings: BackupSettings }>('/0key/api/backups/settings', { method: 'PATCH', body: JSON.stringify(body) }),
  createAppBackup: (includeKeys = true) =>
    req<AppBackupEntry>('/0key/api/backups/app', { method: 'POST', body: JSON.stringify({ include_keys: includeKeys }) }),
  restoreAppBackup: (id: string, opts?: { scope?: RestoreScope; map_home_dir?: boolean }) =>
    req<AppBackupEntry>(`/0key/api/backups/app/${encodeURIComponent(id)}/restore`, {
      method: 'POST',
      body: JSON.stringify({
        scope: opts?.scope || 'all',
        map_home_dir: Boolean(opts?.map_home_dir),
      }),
    }),
  deleteAppBackup: (id: string) =>
    req<{ deleted: boolean }>(`/0key/api/backups/app/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  exportAppBackup: async (opts: {
    include_keys?: boolean
    encrypt?: boolean
    master_password?: string
    export_password?: string
  }): Promise<{ filename: string; text: string }> => {
    const res = await fetch('/0key/api/backups/app/export', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(opts),
    })
    const text = await res.text()
    if (!res.ok) {
      let msg = res.statusText
      try {
        const parsed = JSON.parse(text)
        if (parsed?.error) msg = parsed.error
      } catch { /* ignore */ }
      throw new APIError(res.status, msg)
    }
    const cd = res.headers.get('Content-Disposition') || ''
    const m = /filename="([^"]+)"/.exec(cd)
    return { filename: m?.[1] || '0key-backup.json', text }
  },
  exportAppBackupToFile: (opts: {
    include_keys?: boolean
    encrypt?: boolean
    master_password?: string
    export_password?: string
  }) =>
    req<{ cancelled: boolean; path?: string; filename?: string }>(
      '/0key/api/backups/app/export-file',
      { method: 'POST', body: JSON.stringify(opts) },
    ),
  importAppBackup: (rawJSON: string, opts?: { scope?: RestoreScope; map_home_dir?: boolean; decrypt_password?: string }) => {
    const p = new URLSearchParams()
    if (opts?.scope && opts.scope !== 'all') p.set('scope', opts.scope)
    if (opts?.map_home_dir) p.set('map_home_dir', '1')
    const qs = p.toString()
    const headers: Record<string, string> = { 'Content-Type': 'application/json' }
    if (opts?.decrypt_password) {
      headers['X-Backup-Password'] = opts.decrypt_password
    }
    return req<{ restored: boolean; scope?: RestoreScope; providers: number; agents: number; include_keys: boolean }>(
      `/0key/api/backups/app/import${qs ? `?${qs}` : ''}`,
      {
        method: 'POST',
        body: rawJSON,
        headers,
      },
    )
  },
  snapshotAgentConfigs: (agentId?: string) =>
    req<{ created: HistoryEntry[] }>('/0key/api/backups/agents/snapshot', {
      method: 'POST',
      body: JSON.stringify({ agent_id: agentId || '' }),
    }),

  activity: (agent?: string, errorsOnly?: boolean) => {
    const p = new URLSearchParams()
    if (agent) p.set('agent', agent)
    if (errorsOnly) p.set('errors', '1')
    const qs = p.toString()
    return req<{ entries: ActivityEntry[] }>(`/0key/api/activity${qs ? `?${qs}` : ''}`)
  },

  pollApp: () => req<{ quit_requested: boolean; state_version: number }>('/0key/api/app/poll'),
  extensionStatus: () => req<ExtensionStatus>('/0key/api/extension/status'),
  installExtensionHost: (body: { browsers?: string[]; extension_id: string; replace?: boolean }) =>
    req<{ status: ExtensionStatus }>('/0key/api/extension/install-host', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  vaultSetup: (password: string) =>
    req<{ initialized: boolean; unlocked: boolean; needs_setup: boolean }>('/0key/api/vault/setup', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  vaultUnlock: (password: string) =>
    req<{ initialized: boolean; unlocked: boolean; needs_setup: boolean }>('/0key/api/vault/unlock', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  vaultLock: () =>
    req<{ initialized: boolean; unlocked: boolean; needs_setup: boolean }>('/0key/api/vault/lock', {
      method: 'POST',
    }),
  vaultChangePassword: (current_password: string, new_password: string) =>
    req<{ initialized: boolean; unlocked: boolean; needs_setup: boolean; kdf?: string }>('/0key/api/vault/change-password', {
      method: 'POST',
      body: JSON.stringify({ current_password, new_password }),
    }),
  vaultChangeKDF: (current_password: string, kdf: 'argon2id' | 'pbkdf2-sha256') =>
    req<{ initialized: boolean; unlocked: boolean; needs_setup: boolean; kdf?: string }>('/0key/api/vault/kdf', {
      method: 'POST',
      body: JSON.stringify({ current_password, kdf }),
    }),
  uninstallExtensionHost: (browsers?: string[]) =>
    req<{ removed: string[]; status: ExtensionStatus }>('/0key/api/extension/uninstall-host', {
      method: 'POST',
      body: JSON.stringify({ browsers: browsers || ['all'] }),
    }),
  hideApp: () => req<{ hidden: boolean }>('/0key/api/app/hide', { method: 'POST' }),
  quitApp: (restore: boolean) =>
    req<{ quitting: boolean; restored?: string[] }>('/0key/api/app/quit', {
      method: 'POST',
      body: JSON.stringify({ restore }),
    }),
}
