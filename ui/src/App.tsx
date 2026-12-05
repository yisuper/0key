import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  api,
  APIError,
  type ActivityEntry,
  type AgentItem,
  type DoctorReport,
  type HistoryEntry,
  type ModelRef,
  type ProviderItem,
  type StatusResponse,
} from './api'

type NavTab = 'agents' | 'providers' | 'activity' | 'gateway' | 'settings'

const AGENT_TYPES = ['claude-code', 'codex', 'opencode', 'pi', 'dsh']

export default function App() {
  const [needsAuth, setNeedsAuth] = useState(false)
  const [authInput, setAuthInput] = useState('')
  const [authErr, setAuthErr] = useState('')

  const [tab, setTab] = useState<NavTab>('agents')
  const [status, setStatus] = useState<StatusResponse | null>(null)
  const [agents, setAgents] = useState<AgentItem[]>([])
  const [providers, setProviders] = useState<ProviderItem[]>([])
  const [activity, setActivity] = useState<ActivityEntry[]>([])
  const [history, setHistory] = useState<HistoryEntry[]>([])

  // Drill-down selections
  const [selAgentId, setSelAgentId] = useState<string | null>(null)
  const [selProvId, setSelProvId] = useState<string | null>(null)
  const [selKeyId, setSelKeyId] = useState<string | null>(null)

  // Toast with optional undo
  const [toast, setToast] = useState<{ text: string; backupId?: string } | null>(null)

  const notify = useCallback((text: string, backupId?: string) => {
    setToast({ text, backupId })
  }, [])

  const handleErr = useCallback((err: unknown) => {
    if (err instanceof APIError) {
      if (err.status === 401) {
        setNeedsAuth(true)
        return
      }
      notify(err.message)
      return
    }
    notify(String(err))
  }, [notify])

  const loadAll = useCallback(async () => {
    try {
      const [st, ag, pr] = await Promise.all([api.status(), api.agents(), api.providers()])
      setStatus(st)
      setAgents(ag.agents || [])
      setProviders(pr.providers || [])
      setNeedsAuth(false)
    } catch (err) {
      handleErr(err)
    }
  }, [handleErr])

  useEffect(() => {
    loadAll()
  }, [loadAll])

  // Subscribe to SSE for live updates
  useEffect(() => {
    if (needsAuth) return
    const es = new EventSource('/0key/api/events', { withCredentials: true })
    es.addEventListener('state_changed', () => {
      loadAll()
    })
    es.addEventListener('activity', (ev) => {
      try {
        const entry = JSON.parse((ev as MessageEvent).data) as ActivityEntry
        setActivity((prev) => [entry, ...prev].slice(0, 200))
      } catch {}
    })
    es.addEventListener('imported', (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data)
        notify(`Imported ${d.provider}/${d.key} (${d.models} models)`)
        loadAll()
      } catch {}
    })
    return () => es.close()
  }, [needsAuth, loadAll, notify])

  useEffect(() => {
    if (tab === 'activity') {
      api.activity().then((r) => setActivity(r.entries || [])).catch(handleErr)
    }
    if (tab === 'settings') {
      api.history().then((r) => setHistory(r.history || [])).catch(handleErr)
    }
  }, [tab, handleErr])

  const doLogin = async (e: React.FormEvent) => {
    e.preventDefault()
    setAuthErr('')
    try {
      await api.login(authInput.trim())
      setAuthInput('')
      await loadAll()
    } catch (err) {
      setAuthErr(err instanceof Error ? err.message : 'Invalid key')
    }
  }

  if (needsAuth) {
    return (
      <div className="auth-screen">
        <form className="auth-box" onSubmit={doLogin}>
          <h2 style={{ margin: 0, fontSize: 18 }}>agent-0key</h2>
          <p className="row-sub" style={{ whiteSpace: 'normal' }}>
            Enter the access key shown in your terminal to open WebUI. Only use WebUI on a trusted network.
          </p>
          <input
            className="input"
            type="password"
            placeholder="Access key"
            value={authInput}
            onChange={(e) => setAuthInput(e.target.value)}
            autoFocus
          />
          {authErr && <div style={{ color: 'var(--danger)', fontSize: 13 }}>{authErr}</div>}
          <button className="btn primary" type="submit">Unlock</button>
        </form>
      </div>
    )
  }

  const showGateway = status?.settings.show_gateway_page ?? false
  const allowKeys = status?.capabilities.allow_key_access ?? false

  const undoBackup = async (id: string) => {
    try {
      await api.restoreHistory(id)
      setToast(null)
      notify('Restored previous configuration')
      loadAll()
    } catch (err) {
      handleErr(err)
    }
  }

  const switchTab = (next: NavTab) => {
    setTab(next)
    setSelAgentId(null)
    setSelProvId(null)
    setSelKeyId(null)
  }

  return (
    <div className="layout">
      <aside className="sidebar">
        <div className="sidebar-brand">agent-0key</div>
        <button className={`nav-item ${tab === 'agents' ? 'active' : ''}`} onClick={() => switchTab('agents')}>
          Agents
        </button>
        <button className={`nav-item ${tab === 'providers' ? 'active' : ''}`} onClick={() => switchTab('providers')}>
          Providers
        </button>
        <button className={`nav-item ${tab === 'activity' ? 'active' : ''}`} onClick={() => switchTab('activity')}>
          Activity
        </button>
        {showGateway && (
          <button className={`nav-item ${tab === 'gateway' ? 'active' : ''}`} onClick={() => switchTab('gateway')}>
            Gateway
          </button>
        )}
        <div className="nav-divider" />
        <button className={`nav-item ${tab === 'settings' ? 'active' : ''}`} onClick={() => switchTab('settings')}>
          Settings
        </button>
        <div className="sidebar-spacer" />
        <div className="status-pill">
          <span className={`dot ${status?.gateway.running ? 'ok' : 'err'}`} />
          <span>
            {status?.gateway.running ? `Running :${status.gateway.port}` : 'Gateway stopped'}
          </span>
        </div>
      </aside>

      <main className="main">
        {tab === 'agents' && !selAgentId && (
          <AgentsPage
            agents={agents}
            onSelect={setSelAgentId}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'agents' && selAgentId && (
          <AgentDetailPage
            agent={agents.find((a) => a.id === selAgentId) || null}
            allAgents={agents}
            providers={providers}
            allowKeys={allowKeys}
            onBack={() => setSelAgentId(null)}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'providers' && !selProvId && (
          <ProvidersPage
            providers={providers}
            allowKeys={allowKeys}
            onSelect={setSelProvId}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'providers' && selProvId && !selKeyId && (
          <ProviderDetailPage
            provider={providers.find((p) => p.id === selProvId) || null}
            allowKeys={allowKeys}
            onBack={() => setSelProvId(null)}
            onSelectKey={setSelKeyId}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'providers' && selProvId && selKeyId && (
          <KeyDetailPage
            provider={providers.find((p) => p.id === selProvId) || null}
            keyId={selKeyId}
            allowKeys={allowKeys}
            onBack={() => setSelKeyId(null)}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'activity' && (
          <ActivityPage entries={activity} agents={agents} onRefresh={() => api.activity().then((r) => setActivity(r.entries || [])).catch(handleErr)} />
        )}
        {tab === 'gateway' && status && <GatewayPage status={status} />}
        {tab === 'settings' && status && (
          <SettingsPage
            status={status}
            history={history}
            onRefresh={() => {
              loadAll()
              api.history().then((r) => setHistory(r.history || [])).catch(handleErr)
            }}
            onNotify={notify}
            onError={handleErr}
          />
        )}
      </main>

      {toast && (
        <div className="toast">
          <span>{toast.text}</span>
          {toast.backupId && (
            <button onClick={() => undoBackup(toast.backupId!)}>Undo</button>
          )}
          <button onClick={() => setToast(null)}>Dismiss</button>
        </div>
      )}
    </div>
  )
}

function AgentsPage({
  agents,
  onSelect,
  onRefresh,
  onNotify,
  onError,
}: {
  agents: AgentItem[]
  onSelect: (id: string) => void
  onRefresh: () => void
  onNotify: (msg: string, bak?: string) => void
  onError: (e: unknown) => void
}) {
  const [showHidden, setShowHidden] = useState(false)
  const [adding, setAdding] = useState(false)
  const [newType, setNewType] = useState(AGENT_TYPES[0])
  const [newName, setNewName] = useState('')
  const [newPath, setNewPath] = useState('')

  const visible = agents.filter((a) => !a.hidden)
  const hidden = agents.filter((a) => a.hidden)

  const handleScan = async () => {
    try {
      await api.scanAgents()
      onNotify('Scanned local agents')
      onRefresh()
    } catch (e) { onError(e) }
  }

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      await api.addAgent({ type: newType, name: newName.trim() || newType, config_path: newPath.trim() })
      setAdding(false)
      setNewName('')
      setNewPath('')
      onNotify('Added agent')
      onRefresh()
    } catch (err) { onError(err) }
  }

  const toggleManaged = async (a: AgentItem) => {
    try {
      const res = await api.updateAgent(a.id, { managed: !a.managed })
      onNotify(`${!a.managed ? 'Enabled' : 'Disabled'} ${a.name}`, res.apply_result?.backup_id)
      onRefresh()
    } catch (err) { onError(err) }
  }

  const toggleHidden = async (a: AgentItem) => {
    try {
      await api.updateAgent(a.id, { hidden: !a.hidden })
      onRefresh()
    } catch (err) { onError(err) }
  }

  return (
    <div>
      <div className="header">
        <h1>Agents</h1>
        <div className="row-actions">
          <button className="btn" onClick={handleScan}>Scan</button>
          <button className="btn primary" onClick={() => setAdding(!adding)}>+ Add</button>
        </div>
      </div>

      {adding && (
        <form className="card-form" onSubmit={handleAdd}>
          <div className="form-row">
            <select className="input" value={newType} onChange={(e) => setNewType(e.target.value)}>
              {AGENT_TYPES.map((t) => <option key={t} value={t}>{t}</option>)}
            </select>
            <input className="input" placeholder="Name" value={newName} onChange={(e) => setNewName(e.target.value)} />
            <input className="input" style={{ flex: 1 }} placeholder="Config path (optional; empty = manual)" value={newPath} onChange={(e) => setNewPath(e.target.value)} />
            <button className="btn primary" type="submit">Add</button>
          </div>
        </form>
      )}

      <div className="row-list">
        {visible.length === 0 && (
          <div className="row"><span className="row-sub">No agents yet. Click Scan or + Add.</span></div>
        )}
        {visible.map((a) => (
          <div key={a.id} className="row clickable" onClick={() => onSelect(a.id)}>
            <div className="row-main">
              <div className="row-title">
                <span>{a.name}{a.profile ? ` / ${a.profile}` : ''}</span>
                <span className="badge">{a.type}</span>
                {a.managed && a.issues_count === 0 && <span className="badge ok">Active</span>}
                {a.managed && a.issues_count > 0 && <span className="badge warn">⚠ {a.issues_count} issue(s)</span>}
                {!a.managed && <span className="badge">Unmanaged</span>}
              </div>
              <div className="row-sub">
                {a.default_model_display ? `Default: ${a.default_model_display}` : 'No default model'}
                {a.config_path ? ` · ${a.config_path}` : ' · Manual config'}
              </div>
            </div>
            <div className="row-actions" onClick={(e) => e.stopPropagation()}>
              <button className="btn" onClick={() => toggleManaged(a)}>
                {a.managed ? 'Disable' : 'Manage'}
              </button>
              {a.source !== 'manual' && (
                <button className="btn" onClick={() => toggleHidden(a)}>Hide</button>
              )}
            </div>
          </div>
        ))}
      </div>

      {hidden.length > 0 && (
        <div className="section">
          <button className="btn ghost" onClick={() => setShowHidden(!showHidden)}>
            {showHidden ? '▾' : '▸'} Hidden ({hidden.length})
          </button>
          {showHidden && (
            <div className="row-list" style={{ marginTop: 8 }}>
              {hidden.map((a) => (
                <div key={a.id} className="row">
                  <div className="row-main">
                    <div className="row-title">{a.name} <span className="badge">{a.type}</span></div>
                  </div>
                  <button className="btn" onClick={() => toggleHidden(a)}>Restore</button>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

function AgentDetailPage({
  agent,
  allAgents,
  providers,
  allowKeys,
  onBack,
  onRefresh,
  onNotify,
  onError,
}: {
  agent: AgentItem | null
  allAgents: AgentItem[]
  providers: ProviderItem[]
  allowKeys: boolean
  onBack: () => void
  onRefresh: () => void
  onNotify: (msg: string, bak?: string) => void
  onError: (e: unknown) => void
}) {
  const [doctor, setDoctor] = useState<DoctorReport | null>(null)
  const [search, setSearch] = useState('')
  const [configPath, setConfigPath] = useState(agent?.config_path || '')
  const [revealedKey, setRevealedKey] = useState<string | null>(null)
  const [copyTarget, setCopyTarget] = useState('')

  useEffect(() => {
    setConfigPath(agent?.config_path || '')
    setRevealedKey(null)
    if (agent) {
      api.doctorAgent(agent.id).then(setDoctor).catch(() => {})
    }
  }, [agent?.id, agent?.config_path])

  const compatibleModels = useMemo(() => {
    if (!agent) return []
    const allowed = new Set(agent.allowed_protocols)
    const q = search.trim().toLowerCase()
    const list: { ref: ModelRef; providerName: string; keyName: string; modelId: string; context?: number; protocols: string[] }[] = []
    for (const p of providers) {
      for (const k of p.keys) {
        for (const m of k.models) {
          if (!m.enabled) continue
          if (!m.protocols.some((pr) => allowed.has(pr))) continue
          if (q && !`${p.name}/${k.name}/${m.id}`.toLowerCase().includes(q)) continue
          list.push({
            ref: { key_id: k.id, model_id: m.id },
            providerName: p.name,
            keyName: k.name,
            modelId: m.id,
            context: m.context_window,
            protocols: m.protocols,
          })
        }
      }
    }
    return list
  }, [agent, providers, search])

  if (!agent) return null

  const hasModel = (ref: ModelRef) =>
    (agent.models || []).some((m) => m.key_id === ref.key_id && m.model_id === ref.model_id)

  const isDefault = (ref: ModelRef) =>
    agent.default_model?.key_id === ref.key_id && agent.default_model?.model_id === ref.model_id

  const toggleModel = async (ref: ModelRef) => {
    const cur = agent.models || []
    const next = hasModel(ref)
      ? cur.filter((m) => !(m.key_id === ref.key_id && m.model_id === ref.model_id))
      : [...cur, ref]
    try {
      const res = await api.updateAgent(agent.id, { models: next })
      onNotify(`Updated ${agent.name}`, res.apply_result?.backup_id)
      onRefresh()
    } catch (e) { onError(e) }
  }

  const setDefault = async (ref: ModelRef) => {
    try {
      const res = await api.updateAgent(agent.id, { default_model: ref })
      onNotify(`Updated ${agent.name}`, res.apply_result?.backup_id)
      onRefresh()
    } catch (e) { onError(e) }
  }

  const saveConfigPath = async () => {
    try {
      const res = await api.updateAgent(agent.id, { config_path: configPath.trim() })
      onNotify('Saved config path', res.apply_result?.backup_id)
      onRefresh()
    } catch (e) { onError(e) }
  }

  const revealGatewayKey = async () => {
    try {
      const res = await api.getAgentGatewayKey(agent.id)
      setRevealedKey(res.gateway_key)
    } catch (e) { onError(e) }
  }

  const rotateKey = async () => {
    try {
      await api.rotateAgentGatewayKey(agent.id)
      setRevealedKey(null)
      onNotify('Rotated gateway key')
      onRefresh()
    } catch (e) { onError(e) }
  }

  const copyToTarget = async () => {
    if (!copyTarget) return
    try {
      await api.copyModels(agent.id, [copyTarget])
      onNotify('Copied models to target agent')
      setCopyTarget('')
      onRefresh()
    } catch (e) { onError(e) }
  }

  const otherAgents = allAgents.filter((a) => a.id !== agent.id && !a.hidden)

  return (
    <div>
      <div className="header">
        <div className="breadcrumb">
          <button className="btn ghost" onClick={onBack}>‹ Agents</button>
          <h1>{agent.name}{agent.profile ? ` / ${agent.profile}` : ''}</h1>
          <span className="badge">{agent.type}</span>
        </div>
      </div>

      {doctor && doctor.issues.length > 0 && (
        <div className="banner">
          {doctor.issues.map((iss, i) => (
            <div key={i} style={{ marginBottom: i < doctor.issues.length - 1 ? 6 : 0 }}>
              <strong>{iss.severity === 'error' ? '✗' : '⚠'} {iss.message}</strong>
              {iss.fix && <div className="row-sub">Fix: {iss.fix}</div>}
            </div>
          ))}
        </div>
      )}

      <div className="section" style={{ marginTop: 0 }}>
        <div className="header" style={{ marginBottom: 8 }}>
          <h3 className="section-title" style={{ margin: 0 }}>
            Available Models ({agent.allowed_protocols.join(', ')})
          </h3>
          <input className="input" placeholder="Search models..." value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>
        <table className="table">
          <thead>
            <tr>
              <th>Provider / Key</th>
              <th>Model</th>
              <th>Context</th>
              <th>Default</th>
              <th>Use</th>
            </tr>
          </thead>
          <tbody>
            {compatibleModels.length === 0 && (
              <tr><td colSpan={5} className="row-sub">No enabled compatible models found. Enable models under Providers.</td></tr>
            )}
            {compatibleModels.map((m) => (
              <tr key={`${m.ref.key_id}/${m.ref.model_id}`}>
                <td>{m.providerName} / {m.keyName}</td>
                <td className="mono">{m.modelId}</td>
                <td>{m.context ? `${Math.round(m.context / 1000)}k` : '-'}</td>
                <td>
                  <input type="radio" name="default-model" checked={isDefault(m.ref)} onChange={() => setDefault(m.ref)} />
                </td>
                <td>
                  <input type="checkbox" checked={hasModel(m.ref)} onChange={() => toggleModel(m.ref)} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {otherAgents.length > 0 && (
        <div className="section">
          <h3 className="section-title">Copy Model Setup to Another Agent</h3>
          <div className="form-row">
            <select className="input" value={copyTarget} onChange={(e) => setCopyTarget(e.target.value)}>
              <option value="">Select target agent...</option>
              {otherAgents.map((a) => <option key={a.id} value={a.id}>{a.name}{a.profile ? `/${a.profile}` : ''} ({a.type})</option>)}
            </select>
            <button className="btn" disabled={!copyTarget} onClick={copyToTarget}>Copy</button>
          </div>
        </div>
      )}

      <div className="section">
        <h3 className="section-title">Config File Path</h3>
        <div className="form-row">
          <input
            className="input mono"
            style={{ flex: 1 }}
            placeholder="Leave empty to manage config manually"
            value={configPath}
            onChange={(e) => setConfigPath(e.target.value)}
          />
          <button className="btn" onClick={saveConfigPath}>Save</button>
        </div>
      </div>

      <div className="section">
        <h3 className="section-title">Gateway Key</h3>
        <div className="form-row">
          <span className="mono">{revealedKey || agent.gateway_key_masked || 'Not generated yet'}</span>
          <button className="btn" onClick={revealGatewayKey}>Reveal</button>
          <button className="btn" onClick={rotateKey}>Rotate</button>
          {!allowKeys && <span className="row-sub">Key read/write disabled in default WebUI</span>}
        </div>
      </div>
    </div>
  )
}

function ProvidersPage({
  providers,
  allowKeys,
  onSelect,
  onRefresh,
  onNotify,
  onError,
}: {
  providers: ProviderItem[]
  allowKeys: boolean
  onSelect: (id: string) => void
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const [url, setUrl] = useState('')

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      await api.addProvider(name.trim(), url.trim())
      setAdding(false)
      setName('')
      setUrl('')
      onNotify('Added provider')
      onRefresh()
    } catch (err) { onError(err) }
  }

  return (
    <div>
      <div className="header">
        <h1>Providers</h1>
        <button className="btn primary" onClick={() => setAdding(!adding)}>+ Add</button>
      </div>
      {!allowKeys && (
        <div className="banner">
          WebUI blocks reading or writing API keys by default. To manage keys in WebUI, restart with{' '}
          <span className="mono">agent-0key web --allow-key-access</span> (trusted networks only).
        </div>
      )}
      {adding && (
        <form className="card-form" onSubmit={handleAdd}>
          <div className="form-row">
            <input className="input" placeholder="Name (e.g. newapi)" value={name} onChange={(e) => setName(e.target.value)} required />
            <input className="input" style={{ flex: 1 }} placeholder="Base URL (e.g. https://ai.example.com)" value={url} onChange={(e) => setUrl(e.target.value)} required />
            <button className="btn primary" type="submit">Add</button>
          </div>
        </form>
      )}
      <div className="row-list">
        {providers.length === 0 && <div className="row"><span className="row-sub">No providers yet.</span></div>}
        {providers.map((p) => {
          const enabled = p.keys.reduce((acc, k) => acc + k.models.filter((m) => m.enabled).length, 0)
          return (
            <div key={p.id} className="row clickable" onClick={() => onSelect(p.id)}>
              <div className="row-main">
                <div className="row-title">
                  <span>{p.name}</span>
                  {p.is_new && <span className="badge new">New</span>}
                </div>
                <div className="row-sub">{p.url} · {p.keys.length} key(s) · {enabled} model(s) enabled</div>
              </div>
              <span className="row-sub">›</span>
            </div>
          )
        })}
      </div>
    </div>
  )
}

function ProviderDetailPage({
  provider,
  allowKeys,
  onBack,
  onSelectKey,
  onRefresh,
  onNotify,
  onError,
}: {
  provider: ProviderItem | null
  allowKeys: boolean
  onBack: () => void
  onSelectKey: (id: string) => void
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const [group, setGroup] = useState('')
  const [secret, setSecret] = useState('')

  if (!provider) return null

  const handleAddKey = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      await api.addKey(provider.id, name.trim(), group.trim(), secret.trim())
      setAdding(false)
      setName('')
      setGroup('')
      setSecret('')
      onNotify('Added key')
      onRefresh()
    } catch (err) { onError(err) }
  }

  const handleSync = async () => {
    try {
      await api.syncProvider(provider.id)
      onNotify(`Synced models for ${provider.name}`)
      onRefresh()
    } catch (err) { onError(err) }
  }

  const handleDelete = async () => {
    try {
      await api.deleteProvider(provider.id)
      onNotify(`Deleted ${provider.name}`)
      onBack()
      onRefresh()
    } catch (err) { onError(err) }
  }

  return (
    <div>
      <div className="header">
        <div className="breadcrumb">
          <button className="btn ghost" onClick={onBack}>‹ Providers</button>
          <h1>{provider.name}</h1>
        </div>
        <div className="row-actions">
          <button className="btn" onClick={handleSync}>Sync Models</button>
          <button className="btn primary" onClick={() => setAdding(!adding)}>+ Add Key</button>
        </div>
      </div>
      <div className="row-sub" style={{ marginBottom: 16 }}>{provider.url}</div>

      {adding && (
        <form className="card-form" onSubmit={handleAddKey}>
          <div className="form-row">
            <input className="input" placeholder="Key name" value={name} onChange={(e) => setName(e.target.value)} required />
            <input className="input" placeholder="Group (optional)" value={group} onChange={(e) => setGroup(e.target.value)} />
            <input className="input" type="password" style={{ flex: 1 }} placeholder="API Key (sk-...)" value={secret} onChange={(e) => setSecret(e.target.value)} required />
            <button className="btn primary" type="submit">Save</button>
          </div>
          {!allowKeys && <div className="row-sub">Requires desktop GUI or `agent-0key web --allow-key-access`.</div>}
        </form>
      )}

      <div className="row-list">
        {provider.keys.length === 0 && <div className="row"><span className="row-sub">No keys yet.</span></div>}
        {provider.keys.map((k) => {
          const enabled = k.models.filter((m) => m.enabled).length
          return (
            <div key={k.id} className="row clickable" onClick={() => onSelectKey(k.id)}>
              <div className="row-main">
                <div className="row-title">
                  <span>{k.name}</span>
                  {k.group && <span className="badge">{k.group}</span>}
                </div>
                <div className="row-sub mono">sk-****{k.last4} · {enabled}/{k.models.length} enabled</div>
              </div>
              <span className="row-sub">›</span>
            </div>
          )
        })}
      </div>

      <div className="section">
        <button className="btn danger" onClick={handleDelete}>Delete Provider</button>
      </div>
    </div>
  )
}

function KeyDetailPage({
  provider,
  keyId,
  allowKeys,
  onBack,
  onRefresh,
  onNotify,
  onError,
}: {
  provider: ProviderItem | null
  keyId: string
  allowKeys: boolean
  onBack: () => void
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const [search, setSearch] = useState('')
  const [secret, setSecret] = useState<string | null>(null)
  const key = provider?.keys.find((k) => k.id === keyId)
  if (!provider || !key) return null

  const filtered = key.models.filter((m) => !search.trim() || m.id.toLowerCase().includes(search.trim().toLowerCase()))

  const toggle = async (modelId: string, enabled: boolean) => {
    try {
      await api.updateKeyModels(key.id, enabled ? { enable: [modelId] } : { disable: [modelId] })
      onRefresh()
    } catch (e) { onError(e) }
  }

  const bulk = async (enableAll: boolean) => {
    const ids = filtered.map((m) => m.id)
    try {
      await api.updateKeyModels(key.id, enableAll ? { enable: ids } : { disable: ids })
      onNotify(enableAll ? 'Enabled all visible models' : 'Disabled all visible models')
      onRefresh()
    } catch (e) { onError(e) }
  }

  const reveal = async () => {
    try {
      const r = await api.getKeySecret(key.id)
      setSecret(r.secret)
    } catch (e) { onError(e) }
  }

  return (
    <div>
      <div className="header">
        <div className="breadcrumb">
          <button className="btn ghost" onClick={onBack}>‹ {provider.name}</button>
          <h1>{key.name}</h1>
          {key.group && <span className="badge">{key.group}</span>}
        </div>
      </div>

      <div className="form-row" style={{ marginBottom: 20 }}>
        <span className="mono">{secret || `sk-************${key.last4}`}</span>
        <button className="btn" onClick={reveal}>Reveal</button>
        {!allowKeys && <span className="row-sub">Disabled in default WebUI</span>}
      </div>

      <div className="header" style={{ marginBottom: 10 }}>
        <div className="form-row">
          <button className="btn" onClick={() => bulk(true)}>Select All</button>
          <button className="btn" onClick={() => bulk(false)}>Select None</button>
        </div>
        <input className="input" placeholder="Search models..." value={search} onChange={(e) => setSearch(e.target.value)} />
      </div>

      <div className="row-list">
        {filtered.map((m) => (
          <div key={m.id} className="row">
            <label style={{ display: 'flex', alignItems: 'center', gap: 10, cursor: 'pointer', flex: 1 }}>
              <input type="checkbox" checked={m.enabled} onChange={() => toggle(m.id, !m.enabled)} />
              <span className="mono">{m.id}</span>
            </label>
            <div className="row-actions">
              <span className="row-sub">{m.context_window ? `${Math.round(m.context_window / 1000)}k` : ''}</span>
              <span className="badge">{m.protocols.join(', ')}</span>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

function ActivityPage({
  entries,
  agents,
  onRefresh,
}: {
  entries: ActivityEntry[]
  agents: AgentItem[]
  onRefresh: () => void
}) {
  const [agentFilter, setAgentFilter] = useState('')
  const [errorsOnly, setErrorsOnly] = useState(false)

  const filtered = entries.filter((e) => {
    if (agentFilter && e.agent_id !== agentFilter) return false
    if (errorsOnly && e.status_code < 400 && !e.error) return false
    return true
  })

  return (
    <div>
      <div className="header">
        <h1>Activity</h1>
        <div className="row-actions">
          <select className="input" value={agentFilter} onChange={(e) => setAgentFilter(e.target.value)}>
            <option value="">All agents</option>
            {agents.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
          </select>
          <label style={{ display: 'flex', alignItems: 'center', gap: 5, fontSize: 13 }}>
            <input type="checkbox" checked={errorsOnly} onChange={(e) => setErrorsOnly(e.target.checked)} />
            Errors only
          </label>
          <button className="btn" onClick={onRefresh}>Refresh</button>
        </div>
      </div>

      <table className="table">
        <thead>
          <tr>
            <th>Time</th>
            <th>Agent</th>
            <th>Model</th>
            <th>Route</th>
            <th>Status</th>
            <th>Latency</th>
            <th>Tokens</th>
          </tr>
        </thead>
        <tbody>
          {filtered.length === 0 && (
            <tr><td colSpan={7} className="row-sub">No activity recorded yet.</td></tr>
          )}
          {filtered.map((e) => (
            <tr key={e.id}>
              <td className="mono">{new Date(e.timestamp).toLocaleTimeString()}</td>
              <td>{e.agent_name}</td>
              <td className="mono">{e.model}</td>
              <td>{e.provider_name ? `${e.provider_name}/${e.key_name}` : '-'}</td>
              <td style={{ color: e.status_code >= 400 ? 'var(--danger)' : 'var(--ok)' }}>{e.status_code}</td>
              <td>{e.latency_ms}ms</td>
              <td className="mono">{e.input_tokens || e.output_tokens ? `${e.input_tokens || 0}/${e.output_tokens || 0}` : '-'}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function GatewayPage({ status }: { status: StatusResponse }) {
  const h = status.gateway.health
  return (
    <div>
      <div className="header"><h1>Gateway</h1></div>
      <div className="row-list">
        <div className="row">
          <span className="row-sub">Status</span>
          <span>{status.gateway.running ? `● Running on 127.0.0.1:${status.gateway.port} (pid ${h?.pid ?? '-'})` : '○ Stopped'}</span>
        </div>
        {h && (
          <div className="row">
            <span className="row-sub">Today</span>
            <span>{h.stats.today_requests} requests · {(h.stats.error_rate * 100).toFixed(1)}% errors · p50 {h.stats.p50_latency_ms}ms</span>
          </div>
        )}
        <div className="row">
          <span className="row-sub">LLM Endpoints</span>
          <span className="mono">/v1/messages · /v1/responses · /v1/chat/completions · /v1/models</span>
        </div>
        <div className="row">
          <span className="row-sub">Internal</span>
          <span className="mono">/0key/api · /0key/catalog/&lt;agent&gt;</span>
        </div>
      </div>
    </div>
  )
}

function SettingsPage({
  status,
  history,
  onRefresh,
  onNotify,
  onError,
}: {
  status: StatusResponse
  history: HistoryEntry[]
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const [port, setPort] = useState(String(status.settings.gateway_port))

  const update = async (patch: Partial<StatusResponse['settings']>) => {
    try {
      await api.updateSettings(patch)
      onNotify('Saved settings')
      onRefresh()
    } catch (e) { onError(e) }
  }

  const restore = async (id: string) => {
    try {
      await api.restoreHistory(id)
      onNotify(`Restored backup ${id}`)
      onRefresh()
    } catch (e) { onError(e) }
  }

  return (
    <div>
      <div className="header"><h1>Settings</h1></div>

      <div className="row-list">
        <div className="row">
          <div className="row-main">
            <div className="row-title">Gateway Port</div>
            <div className="row-sub">Local port for the LLM pass-through gateway</div>
          </div>
          <div className="row-actions">
            <input className="input mono" style={{ width: 90 }} value={port} onChange={(e) => setPort(e.target.value)} />
            <button className="btn" onClick={() => update({ gateway_port: Number(port) })}>Save</button>
          </div>
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">Direct Config Mode (Disable Gateway)</div>
            <div className="row-sub">Warning: writes real provider API keys directly into agent config files</div>
          </div>
          <input
            type="checkbox"
            checked={status.settings.gateway_disabled}
            onChange={(e) => update({ gateway_disabled: e.target.checked })}
          />
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">Show Gateway Page (Advanced)</div>
            <div className="row-sub">Show the Gateway tab in the sidebar</div>
          </div>
          <input
            type="checkbox"
            checked={status.settings.show_gateway_page}
            onChange={(e) => update({ show_gateway_page: e.target.checked })}
          />
        </div>
      </div>

      <div className="section">
        <h3 className="section-title">Backup History</h3>
        <div className="row-list">
          {history.length === 0 && <div className="row"><span className="row-sub">No backups yet.</span></div>}
          {history.map((h) => (
            <div key={h.id} className="row">
              <div className="row-main">
                <div className="row-title">{h.agent_name} <span className="badge">{h.action}</span></div>
                <div className="row-sub mono">{new Date(h.timestamp).toLocaleString()} · {h.summary || h.id}</div>
              </div>
              <button className="btn" onClick={() => restore(h.id)}>Restore</button>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
