import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import icon0key from './assets/icons/0key.png'
import {
  createTranslator,
  I18nProvider,
  LOCALES,
  normalizeLanguagePref,
  resolveLocale,
  useI18n,
  type LanguagePref,
  type TranslateFn,
} from './i18n'
import iconClaudeCode from './assets/icons/claude-code.svg'
import iconCodex from './assets/icons/codex.svg'
import iconDsh from './assets/icons/dsh.svg'
import iconOpenCode from './assets/icons/opencode.svg'
import iconPi from './assets/icons/pi.svg'
import {
  api,
  APIError,
  type ActivityEntry,
  type AgentItem,
  type AppBackupEntry,
  type BackupsOverview,
  type BackupSettings,
  type DoctorIssue,
  type DoctorReport,
  type ExtensionImportNotice,
  type ExtensionStatus,
  type HistoryEntry,
  type ModelItem,
  type ModelRef,
  type ProviderIcon,
  type RestoreScope,
  type ProviderItem,
  type StatusResponse,
} from './api'

type NavTab = 'agents' | 'providers' | 'activity' | 'backup' | 'gateway' | 'settings' | 'about'

const AGENT_TYPES = ['claude-code', 'codex', 'opencode', 'pi', 'dsh', 'other']
const ALL_PROTOCOLS = ['anthropic', 'responses', 'chat']
const ICON_COLORS = ['#1d1d1f', '#4D9ABF', '#66A071', '#F1BE58', '#F09082', '#af52de', '#5856d6', '#00a3a3']
const NO_AUTO_CAP = {
  autoCapitalize: 'none',
  autoCorrect: 'off',
  spellCheck: false,
} as const

interface FriendlyError {
  summary: string
  action: string
  detail: string
}

function formatFriendlyError(raw: string): FriendlyError {
  const detail = raw.trim()
  const lower = detail.toLowerCase()
  if (lower.includes('401') || lower.includes('invalid token') || lower.includes('unauthorized') || lower.includes('invalid api key') || lower.includes('incorrect api key')) {
    return {
      summary: 'This API key is invalid or has expired.',
      action: 'Check the key on your provider’s website and update it with a valid key.',
      detail,
    }
  }
  if (lower.includes('403') || lower.includes('forbidden') || lower.includes('permission')) {
    return {
      summary: 'This API key doesn’t have permission for this request.',
      action: 'Check the key’s group permissions or account status on your provider’s website.',
      detail,
    }
  }
  if (lower.includes('429') || lower.includes('rate limit') || lower.includes('quota') || lower.includes('insufficient')) {
    return {
      summary: 'Rate limit reached or quota exhausted.',
      action: 'Wait a moment or check your balance on the provider’s website.',
      detail,
    }
  }
  if (lower.includes('404') || lower.includes('not found') || lower.includes('invalid url')) {
    return {
      summary: 'The provider address doesn’t match a supported API endpoint.',
      action: 'Double-check the provider URL.',
      detail,
    }
  }
  if (lower.includes('500') || lower.includes('502') || lower.includes('503') || lower.includes('504')) {
    return {
      summary: 'The provider’s server is temporarily unavailable.',
      action: 'Try again in a moment.',
      detail,
    }
  }
  if (lower.includes('timeout') || lower.includes('deadline exceeded') || lower.includes('no such host') || lower.includes('connection refused') || lower.includes('tls') || lower.includes('x509') || lower.includes('cannot reach')) {
    return {
      summary: 'Could not connect to the provider over HTTPS.',
      action: 'Check your network connection, proxy settings, or the provider URL.',
      detail,
    }
  }
  return {
    summary: 'Something went wrong while contacting the provider.',
    action: 'Please try again, or copy the error details for troubleshooting.',
    detail,
  }
}

function copyText(text: string, onCopied: () => void) {
  if (navigator.clipboard?.writeText) {
    navigator.clipboard.writeText(text).then(onCopied).catch(() => {})
    return
  }
  const ta = document.createElement('textarea')
  ta.value = text
  document.body.appendChild(ta)
  ta.select()
  document.execCommand('copy')
  document.body.removeChild(ta)
  onCopied()
}

function displayURL(raw: string): string {
  return raw.replace(/^https?:\/\//i, '').replace(/\/+$/, '')
}

function parseImportText(raw: string): { url: string; key: string; name?: string; key_name?: string; group?: string } | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  const tryParse = (s: string) => {
    try {
      const obj = JSON.parse(s)
      if (obj && typeof obj === 'object' && typeof obj.url === 'string' && typeof obj.key === 'string') {
        const url = obj.url.trim()
        const key = obj.key.trim()
        if (url && key) {
          return {
            url,
            key,
            name: typeof obj.name === 'string' ? obj.name.trim() : undefined,
            key_name: typeof obj.key_name === 'string' ? obj.key_name.trim() : undefined,
            group: typeof obj.group === 'string' ? obj.group.trim() : undefined,
          }
        }
      }
    } catch {
      return null
    }
    return null
  }
  const direct = tryParse(trimmed)
  if (direct) return direct
  const start = trimmed.indexOf('{')
  const end = trimmed.lastIndexOf('}')
  if (start >= 0 && end > start) {
    return tryParse(trimmed.slice(start, end + 1))
  }
  return null
}

function shortenHome(text: string, homeDir?: string): string {
  if (!text || !homeDir) return text
  const cleanHome = homeDir.replace(/[/\\]+$/, '')
  if (!cleanHome) return text
  const escaped = cleanHome.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return text.replace(new RegExp(`${escaped}(?=[/\\\\"'\\s,;:)]|$)`, 'g'), '~')
}

function ProviderIconBadge({
  provider,
  size = 28,
}: {
  provider: { name: string; icon?: ProviderIcon }
  size?: number
}) {
  const icon = provider.icon
  if (icon?.data_url) {
    return (
      <img
        src={icon.data_url}
        alt={provider.name}
        style={{
          width: size,
          height: size,
          borderRadius: Math.round(size * 0.25),
          objectFit: 'contain',
          flexShrink: 0,
          background: 'var(--sidebar-bg)',
          border: '1px solid var(--border)',
          padding: 2,
        }}
      />
    )
  }
  const ch = (icon?.text?.trim() || provider.name[0] || 'P').slice(0, 2).toUpperCase()
  const bg = icon?.color || undefined
  return (
    <div
      className="model-icon"
      title={provider.name}
      style={{
        width: size,
        height: size,
        borderRadius: Math.round(size * 0.25),
        fontSize: Math.max(11, Math.round(size * 0.42)),
        background: bg || 'var(--sidebar-bg)',
        color: bg ? '#ffffff' : 'var(--text)',
        borderColor: bg ? 'transparent' : 'var(--border)',
      }}
    >
      {ch}
    </div>
  )
}

const AGENT_ICONS: Record<string, string> = {
  'claude-code': iconClaudeCode,
  codex: iconCodex,
  opencode: iconOpenCode,
  pi: iconPi,
  dsh: iconDsh,
}

function AgentIcon({ type }: { type: string }) {
  const src = AGENT_ICONS[type]
  if (!src) {
    if (type === 'other') {
      return (
        <span className="model-icon" style={{ width: 24, height: 24 }} title="Other">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="3" width="7" height="7" rx="1.5" />
            <rect x="3" y="14" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
          </svg>
        </span>
      )
    }
    return <span className="model-icon" style={{ width: 24, height: 24, fontSize: 11 }}>{type[0]?.toUpperCase() || 'A'}</span>
  }
  return <img className="agent-icon" src={src} alt={type} title={type} />
}

interface CopiedModelMeta {
  fromName: string
  context_window?: number
  max_tokens?: number
  reasoning?: boolean
  input?: string[]
  protocols: string[]
}

interface CtxMenuState {
  x: number
  y: number
  items: { label: string; disabled?: boolean; onClick: () => void }[]
}

interface EditingModelState {
  keyId: string
  providerName: string
  keyName: string
  model: ModelItem
}

interface RenameModalState {
  title: string
  name: string
  withGroup?: boolean
  group?: string
  onSubmit: (name: string, group?: string) => Promise<void>
}

function BrandLogo({ iconSize = 22, fontSize = 16 }: { iconSize?: number; fontSize?: number }) {
  return (
    <span className="brand-logo" style={{ fontSize }}>
      <img
        src={icon0key}
        alt="0key"
        className="brand-logo-icon"
        style={{ width: iconSize, height: iconSize }}
      />
      <span className="brand-logo-text" aria-label="0key">
        <span style={{ color: '#4D9ABF' }}>0</span>
        <span style={{ color: '#F09082' }}>k</span>
        <span style={{ color: '#F1BE58' }}>e</span>
        <span style={{ color: '#66A071' }}>y</span>
      </span>
    </span>
  )
}

function BreadcrumbNav({ items }: { items: { label: string; onClick?: () => void }[] }) {
  return (
    <nav className="breadcrumb-nav" aria-label="Breadcrumb">
      {items.map((item, idx) => {
        const isLast = idx === items.length - 1
        return (
          <span key={`${item.label}-${idx}`} style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
            {idx > 0 && <span className="breadcrumb-sep" aria-hidden="true">/</span>}
            {!isLast && item.onClick ? (
              <button type="button" className="breadcrumb-link" onClick={item.onClick}>
                {item.label}
              </button>
            ) : (
              <span className="breadcrumb-current" aria-current={isLast ? 'page' : undefined}>
                {item.label}
              </span>
            )}
          </span>
        )
      })}
    </nav>
  )
}

function InlineEditable({
  value,
  placeholder,
  variant = 'title',
  onSave,
}: {
  value: string
  placeholder?: string
  variant?: 'title' | 'badge'
  onSave: (next: string) => Promise<void> | void
}) {
  const { t } = useI18n()
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(value)

  useEffect(() => {
    setDraft(value)
  }, [value])

  const commit = async () => {
    setEditing(false)
    const trimmed = draft.trim()
    if (trimmed === value) return
    if (variant === 'title' && !trimmed) {
      setDraft(value)
      return
    }
    await onSave(trimmed)
  }

  if (editing) {
    return (
      <input
        {...NO_AUTO_CAP}
        className={variant === 'title' ? 'inline-input-title' : 'inline-input-badge'}
        value={draft}
        placeholder={placeholder}
        autoFocus
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault()
            commit()
          } else if (e.key === 'Escape') {
            setDraft(value)
            setEditing(false)
          }
        }}
      />
    )
  }

  if (variant === 'badge') {
    return (
      <span
        className={value ? 'badge inline-editable' : 'inline-editable empty'}
        data-tip={t('common.clickToEditGroup')}
        onClick={() => setEditing(true)}
      >
        {value || placeholder || '+ group'}
      </span>
    )
  }

  return (
    <h1
      className="inline-editable"
      data-tip={t('common.clickToRename')}
      onClick={() => setEditing(true)}
    >
      {value}
    </h1>
  )
}

function uiDoctorMessage(iss: DoctorIssue, t: TranslateFn): string {
  const msg = iss.message
  switch (iss.code) {
    case 'gateway_stopped':
      return t('doctor.msg.gateway_stopped')
    case 'no_models':
      return t('doctor.msg.no_models')
    case 'config_path_missing': {
      const m = msg.match(/^Config path (.+) does not exist$/)
      return m ? t('doctor.msg.config_path_missing', { path: m[1] }) : msg
    }
    case 'claude_config_dir_relative': {
      const m = msg.match(/^CLAUDE_CONFIG_DIR=(.+) is a relative path/)
      return m ? t('doctor.msg.claude_config_dir_relative', { dir: m[1] }) : msg
    }
    case 'claude_config_dir_mismatch':
    case 'codex_home_mismatch':
    case 'opencode_config_dir_mismatch':
    case 'pi_agent_dir_mismatch':
    case 'dsh_home_mismatch': {
      const m = msg.match(/^([A-Z0-9_]+)=(.+) points to a different directory than (.+)$/)
      return m ? t('doctor.msg.env_dir_mismatch', { env: m[1], dir: m[2], target: m[3] }) : msg
    }
    case 'env_anthropic_model': {
      const m = msg.match(/^Shell env ANTHROPIC_MODEL=(.+) overrides/)
      return m ? t('doctor.msg.env_anthropic_model', { val: m[1] }) : msg
    }
    case 'claude_cloud_bypass': {
      const m = msg.match(/^([A-Z0-9_]+) is enabled/)
      return m ? t('doctor.msg.claude_cloud_bypass', { env: m[1] }) : msg
    }
    case 'claude_managed_settings': {
      const m = msg.match(/^Enterprise managed settings found at (.+) \(highest priority\)$/)
      return m ? t('doctor.msg.claude_managed_settings', { path: m[1] }) : msg
    }
    case 'claude_project_settings': {
      const m = msg.match(/^Project config (.+) may override/)
      return m ? t('doctor.msg.claude_project_settings', { path: m[1] }) : msg
    }
    case 'codex_home_invalid': {
      const m = msg.match(/^CODEX_HOME=(.+) does not exist/)
      return m ? t('doctor.msg.codex_home_invalid', { dir: m[1] }) : msg
    }
    case 'codex_managed_config': {
      const m = msg.match(/^Managed Codex policy found at (.+)$/)
      return m ? t('doctor.msg.codex_managed_config', { path: m[1] }) : msg
    }
    case 'codex_auth_conflict': {
      const m = msg.match(/contains (.+) which is mutually exclusive/)
      return m ? t('doctor.msg.codex_auth_conflict', { field: m[1] }) : msg
    }
    case 'opencode_config_overlay': {
      const m = msg.match(/^OPENCODE_CONFIG=(.+) overlays/)
      return m ? t('doctor.msg.opencode_config_overlay', { path: m[1] }) : msg
    }
    case 'opencode_config_content':
      return t('doctor.msg.opencode_config_content')
    case 'opencode_system_config': {
      const m = msg.match(/^System-managed opencode config found in (.+)$/)
      return m ? t('doctor.msg.opencode_system_config', { path: m[1] }) : msg
    }
    case 'opencode_ancestor_config': {
      const m = msg.match(/^Ancestor project config (.+) may override/)
      return m ? t('doctor.msg.opencode_ancestor_config', { path: m[1] }) : msg
    }
    case 'pi_auth_json_override': {
      const m = msg.match(/^(.+) contains a stored "0key" credential/)
      return m ? t('doctor.msg.pi_auth_json_override', { path: m[1] }) : msg
    }
    case 'pi_project_settings': {
      const m = msg.match(/^Project (.+) sets defaultProvider/)
      return m ? t('doctor.msg.pi_project_settings', { path: m[1] }) : msg
    }
    case 'dsh_global_patch_override': {
      const m = msg.match(/^Global (.+) defines llm-pi-ai and overrides profile patch (.+)$/)
      return m ? t('doctor.msg.dsh_global_patch_override', { global: m[1], patch: m[2] }) : msg
    }
    case 'dsh_creds_missing': {
      const m = msg.match(/^(.+) is missing$/)
      return m ? t('doctor.msg.dsh_creds_missing', { path: m[1] }) : msg
    }
    case 'dsh_creds_perm': {
      const m = msg.match(/^(.+) has mode ([0-9]+);/)
      return m ? t('doctor.msg.dsh_creds_perm', { path: m[1], mode: m[2] }) : msg
    }
    case 'dsh_creds_key_missing': {
      const m = msg.match(/^(.+) is missing refs\.ZEROKEY_GATEWAY_KEY$/)
      return m ? t('doctor.msg.dsh_creds_key_missing', { path: m[1] }) : msg
    }
    case 'dsh_legacy_settings': {
      const m = msg.match(/^Unimported legacy (.+) still exists$/)
      return m ? t('doctor.msg.dsh_legacy_settings', { path: m[1] }) : msg
    }
    default: {
      if (iss.code.startsWith('env_')) {
        const m = msg.match(/^Shell env ([A-Z0-9_]+) is set/)
        if (m) return t('doctor.msg.env_conflict', { env: m[1] })
      }
      return msg
    }
  }
}

function uiDoctorFix(iss: DoctorIssue, t: TranslateFn): string | undefined {
  if (iss.fix) {
    const fileMatch = iss.fix.match(/^remove ([A-Z0-9_]+) from (.+) line (\d+)$/)
    if (fileMatch) {
      return t('doctor.fix.remove_env_from_file', { env: fileMatch[1], file: fileMatch[2], line: fileMatch[3] })
    }
  }
  switch (iss.code) {
    case 'no_models':
      return t('doctor.fix.no_models')
    case 'gateway_stopped':
      return t('doctor.fix.gateway_stopped')
    case 'config_path_missing':
      return t('doctor.fix.config_path_missing')
    case 'dsh_creds_missing':
    case 'dsh_creds_key_missing':
    case 'codex_auth_conflict':
      return t('doctor.fix.rewrite_config')
    case 'claude_config_dir_relative':
      return t('doctor.fix.claude_config_dir_relative')
    case 'claude_managed_settings':
      return t('doctor.fix.claude_managed_settings')
    case 'claude_project_settings':
      return t('doctor.fix.claude_project_settings')
    case 'codex_home_invalid':
      return t('doctor.fix.codex_home_invalid')
    case 'codex_managed_config':
      return t('doctor.fix.codex_managed_config')
    case 'opencode_system_config':
    case 'opencode_ancestor_config':
      return t('doctor.fix.opencode_override')
    case 'pi_auth_json_override': {
      const m = iss.fix?.match(/^Remove the "0key" entry from (.+)$/)
      return m ? t('doctor.fix.pi_auth_json_override', { path: m[1] }) : iss.fix
    }
    case 'pi_project_settings':
      return t('doctor.fix.pi_project_settings')
    case 'dsh_global_patch_override': {
      const m = iss.fix?.match(/^Remove the llm-pi-ai entry from (.+)$/)
      return m ? t('doctor.fix.dsh_global_patch_override', { global: m[1] }) : iss.fix
    }
    case 'dsh_creds_perm': {
      const m = iss.fix?.match(/^Run `chmod 600 (.+)`$/)
      return m ? t('doctor.fix.dsh_creds_perm', { path: m[1] }) : iss.fix
    }
    case 'dsh_legacy_settings':
      return t('doctor.fix.dsh_legacy_settings')
    default: {
      const unsetMatch = iss.fix?.match(/^Unset ([A-Z0-9_]+)/)
      if (unsetMatch) {
        return t('doctor.fix.unset_env', { env: unsetMatch[1] })
      }
      return iss.fix
    }
  }
}

function reorderList<T>(items: T[], fromIdx: number, toIdx: number): T[] {
  if (fromIdx === toIdx || fromIdx < 0 || toIdx < 0 || fromIdx >= items.length || toIdx >= items.length) {
    return items
  }
  const next = [...items]
  const [moved] = next.splice(fromIdx, 1)
  next.splice(toIdx, 0, moved)
  return next
}

function menuPosFromButton(el: HTMLElement): { x: number; y: number } {
  const rect = el.getBoundingClientRect()
  const menuW = 200
  const x = Math.max(8, Math.min(rect.right - menuW, window.innerWidth - menuW - 8))
  const y = Math.min(rect.bottom + 4, window.innerHeight - 180)
  return { x, y }
}

export default function App() {
  const [needsAuth, setNeedsAuth] = useState(false)
  const [authInput, setAuthInput] = useState('')
  const [authErr, setAuthErr] = useState('')

  const [tab, setTab] = useState<NavTab>('agents')
  const [status, setStatus] = useState<StatusResponse | null>(null)
  const [appearance, setAppearance] = useState<'auto' | 'light' | 'dark'>(() => {
    try {
      const saved = localStorage.getItem('0key_appearance')
      if (saved === 'light' || saved === 'dark' || saved === 'auto') return saved
    } catch {}
    return 'auto'
  })
  const [language, setLanguage] = useState<LanguagePref>(() => {
    try {
      return normalizeLanguagePref(localStorage.getItem('0key_language'))
    } catch {
      return 'auto'
    }
  })
  const resolvedLocale = useMemo(() => resolveLocale(language), [language])
  const t = useMemo(() => createTranslator(resolvedLocale), [resolvedLocale])

  useEffect(() => {
    const serverLang = status?.settings.language
    if (serverLang) {
      const norm = normalizeLanguagePref(serverLang)
      setLanguage(norm)
      try { localStorage.setItem('0key_language', norm) } catch {}
    }
  }, [status?.settings.language])

  useEffect(() => {
    if (!status || sysProxyCheckedRef.current) return
    sysProxyCheckedRef.current = true
    const sp = status.settings.system_proxy
    if (
      sp?.url &&
      !status.settings.system_proxy_prompt_muted &&
      (!status.settings.proxy_enabled || status.settings.proxy_url !== sp.url)
    ) {
      setSysProxyPrompt(sp)
    }
  }, [status])

  useEffect(() => {
    document.documentElement.lang = resolvedLocale
  }, [resolvedLocale])

  useEffect(() => {
    const serverPref = status?.settings.appearance
    if (serverPref === 'auto' || serverPref === 'light' || serverPref === 'dark') {
      setAppearance(serverPref)
      try { localStorage.setItem('0key_appearance', serverPref) } catch {}
    }
  }, [status?.settings.appearance])

  useEffect(() => {
    const mq = typeof window !== 'undefined' && window.matchMedia
      ? window.matchMedia('(prefers-color-scheme: dark)')
      : null
    const applyTheme = () => {
      const dark = appearance === 'dark' || (appearance === 'auto' && Boolean(mq?.matches))
      document.documentElement.dataset.theme = dark ? 'dark' : 'light'
    }
    applyTheme()
    if (appearance === 'auto' && mq) {
      mq.addEventListener('change', applyTheme)
      return () => mq.removeEventListener('change', applyTheme)
    }
  }, [appearance])
  const [agents, setAgents] = useState<AgentItem[]>([])
  const [providers, setProviders] = useState<ProviderItem[]>([])
  const [activity, setActivity] = useState<ActivityEntry[]>([])
  const [extStatus, setExtStatus] = useState<ExtensionStatus | null>(null)
  const [pairModalOpen, setPairModalOpen] = useState(false)

  // Drill-down selections
  const [selAgentId, setSelAgentId] = useState<string | null>(null)
  const [selProvId, setSelProvId] = useState<string | null>(null)
  const [selKeyId, setSelKeyId] = useState<string | null>(null)
  const [autoTestKeyId, setAutoTestKeyId] = useState<string | null>(null)
  const [historyModalAgent, setHistoryModalAgent] = useState<AgentItem | null>(null)

  // In-app clipboard for right-click Copy/Paste
  const [copiedAgent, setCopiedAgent] = useState<{ id: string; name: string } | null>(null)
  const [copiedModelMeta, setCopiedModelMeta] = useState<CopiedModelMeta | null>(null)

  // Overlays: context menu, model metadata editor modal, provider icon modal, rename modal, alert modal, quit modal, toast
  const [ctxMenu, setCtxMenu] = useState<CtxMenuState | null>(null)
  const [editingModel, setEditingModel] = useState<EditingModelState | null>(null)
  const [editingProvIcon, setEditingProvIcon] = useState<ProviderItem | null>(null)
  const [renameModal, setRenameModal] = useState<RenameModalState | null>(null)
  const [alertModal, setAlertModal] = useState<{ title: string; message: string; action?: string; detail?: string } | null>(null)
  const [quitStep, setQuitStep] = useState<0 | 1 | 2>(0)
  const [quitting, setQuitting] = useState(false)
  const [sysProxyPrompt, setSysProxyPrompt] = useState<{ url: string; username?: string; source: string } | null>(null)
  const sysProxyCheckedRef = useRef(false)
  const [toast, setToast] = useState<{ text: string; backupId?: string } | null>(null)

  const homeDirRef = useRef<string | undefined>(undefined)
  homeDirRef.current = status?.home_dir
  const isDesktopRef = useRef(false)
  isDesktopRef.current = Boolean(status?.capabilities?.is_desktop)

  const notify = useCallback((text: string, backupId?: string) => {
    setToast({ text: shortenHome(text, homeDirRef.current), backupId })
  }, [])

  const handleErr = useCallback((err: unknown) => {
    if (err instanceof APIError) {
      if (
        !isDesktopRef.current &&
        err.status === 401 &&
        (err.code === 'auth_required' || (!err.code && err.message === 'authentication required'))
      ) {
        setNeedsAuth(true)
        return
      }
      if (err.code === 'https_required') {
        const fe = formatFriendlyError(err.message)
        setAlertModal({
          title: 'Cannot Add Provider',
          message: fe.summary,
          action: fe.action,
          detail: fe.detail,
        })
        return
      }
      if (err.code === 'key_verification_failed') {
        const fe = formatFriendlyError(err.message)
        setAlertModal({
          title: t('error.keyVerificationFailed'),
          message: fe.summary,
          action: fe.action,
          detail: fe.detail,
        })
        return
      }
      if (err.code === 'model_in_use') {
        const d = err.data || {}
        const targetType = typeof d.target_type === 'string' ? d.target_type : ''
        const targetName = typeof d.target_name === 'string' ? d.target_name : ''
        const agentsList = Array.isArray(d.agents) ? d.agents.join(', ') : ''
        let msg = shortenHome(err.message, homeDirRef.current)
        if (targetName && agentsList) {
          if (targetType === 'provider') {
            msg = t('error.cannotDisableProvider', { name: targetName, agents: agentsList })
          } else if (targetType === 'key') {
            msg = t('error.cannotDisableKey', { name: targetName, agents: agentsList })
          } else if (targetType === 'model') {
            msg = t('error.cannotDisableModel', { name: targetName, agents: agentsList })
          } else if (targetType === 'hide') {
            msg = t('error.cannotHideModel', { name: targetName, agents: agentsList })
          }
        }
        setAlertModal({
          title: t('error.modelInUseTitle'),
          message: msg,
        })
        return
      }
      notify(err.message)
      return
    }
    notify(String(err))
  }, [notify, t])

  const loadAll = useCallback(async () => {
    try {
      const [st, ag, pr, ext] = await Promise.all([
        api.status(),
        api.agents(),
        api.providers(),
        api.extensionStatus().catch(() => null),
      ])
      setStatus(st)
      setAgents(ag.agents || [])
      setProviders(pr.providers || [])
      if (ext) setExtStatus(ext)
      setNeedsAuth(false)
    } catch (err) {
      handleErr(err)
    }
  }, [handleErr])

  useEffect(() => {
    loadAll()
  }, [loadAll])

  // Auto-dismiss toast (slightly longer when Undo is offered)
  useEffect(() => {
    if (!toast) return
    const ms = toast.backupId ? 6000 : 3500
    const timer = window.setTimeout(() => setToast(null), ms)
    return () => window.clearTimeout(timer)
  }, [toast])

  // Close context menu on any global click or Escape
  useEffect(() => {
    if (!ctxMenu) return
    const close = () => setCtxMenu(null)
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setCtxMenu(null) }
    window.addEventListener('click', close)
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('click', close)
      window.removeEventListener('keydown', onKey)
    }
  }, [ctxMenu])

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
    es.addEventListener('extension_imported', (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data) as ExtensionImportNotice
        if (d.batch_count && d.batch_count > 1) {
          notify(t('ext.importedBatchToast', { count: d.batch_count, provider: d.provider_name || '' }))
        } else {
          const target = d.key_name ? `${d.provider_name} / ${d.key_name}` : d.provider_name
          notify(t('ext.importedToast', { target, models: d.models_total ?? 0 }))
        }
        loadAll()
      } catch {}
    })
    es.addEventListener('quit_requested', () => {
      setQuitStep(1)
    })
    return () => es.close()
  }, [needsAuth, loadAll, notify, t])

  // Poll lightweight in-process desktop signals (quit_requested, tray state sync).
  // Bypasses SSE buffering in WebView2 and Wails ExecJS runtimeLoaded gating.
  const stateVersionRef = useRef<number | null>(null)
  useEffect(() => {
    if (!status?.capabilities.is_desktop) return
    let active = true
    const poll = () => {
      api.pollApp().then((res) => {
        if (!active) return
        if (res.quit_requested) {
          setQuitStep(1)
        }
        if (stateVersionRef.current !== null && res.state_version !== stateVersionRef.current) {
          loadAll()
        }
        stateVersionRef.current = res.state_version
      }).catch(() => {})
    }
    poll()
    const onVisibility = () => {
      if (document.visibilityState === 'visible') poll()
    }
    window.addEventListener('focus', poll)
    document.addEventListener('visibilitychange', onVisibility)
    const timer = window.setInterval(poll, 1000)
    return () => {
      active = false
      window.removeEventListener('focus', poll)
      document.removeEventListener('visibilitychange', onVisibility)
      window.clearInterval(timer)
    }
  }, [status?.capabilities.is_desktop, loadAll])

  // Also intercept Alt+Q / Cmd+Q inside the desktop WebView.
  useEffect(() => {
    if (!status?.capabilities.is_desktop) return
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.altKey || e.metaKey) && (e.key.toLowerCase() === 'q' || e.code === 'KeyQ')) {
        e.preventDefault()
        if (
          status.capabilities.owns_gateway &&
          !status.settings.gateway_disabled &&
          agents.some((a) => a.managed && !a.hidden)
        ) {
          setQuitStep(1)
        } else {
          api.quitApp(false).catch(() => {})
        }
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [status, agents])

  useEffect(() => {
    if (tab === 'activity') {
      api.activity().then((r) => setActivity(r.entries || [])).catch(handleErr)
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

  const quitModals = (
    <>
      {quitStep === 1 && (
        <div className="modal-backdrop" onClick={() => setQuitStep(0)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{t('quit.title')}</h2>
            <p style={{ margin: 0 }}>
              {t('quit.body')}
            </p>
            <div className="modal-footer">
              <button
                type="button"
                className="btn danger"
                onClick={() => setQuitStep(2)}
              >
                {t('quit.quit0key')}
              </button>
              <div style={{ flex: 1 }} />
              <button
                type="button"
                className="btn primary"
                onClick={async () => {
                  setQuitStep(0)
                  try { await api.hideApp() } catch {}
                }}
              >
                {t('quit.hideToTray')}
              </button>
            </div>
          </div>
        </div>
      )}

      {quitStep === 2 && (
        <div className="modal-backdrop" onClick={() => !quitting && setQuitStep(0)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{t('quit.restoreConfigs')}</h2>
            <p style={{ margin: 0 }}>
              {t('quit.restoreDesc')}
            </p>
            <div className="modal-footer">
              <button
                type="button"
                className="btn"
                disabled={quitting}
                onClick={async () => {
                  setQuitting(true)
                  try { await api.quitApp(false) } catch (err) { setQuitting(false); handleErr(err) }
                }}
              >
                {t('quit.quit0key')}
              </button>
              <div style={{ flex: 1 }} />
              <button
                type="button"
                className="btn primary"
                disabled={quitting}
                onClick={async () => {
                  setQuitting(true)
                  try { await api.quitApp(true) } catch (err) { setQuitting(false); handleErr(err) }
                }}
              >
                {quitting ? t('quit.quitting') : `${t('common.restore')} & ${t('quit.quit0key')}`}
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  )

  if (needsAuth) {
    return (
      <I18nProvider language={language}>
        <div className="auth-screen">
          <form className="auth-box" onSubmit={doLogin}>
            <h2 style={{ margin: 0 }}><BrandLogo iconSize={24} fontSize={18} /></h2>
            <p className="row-sub" style={{ whiteSpace: 'normal' }}>
              {t('auth.prompt')}
            </p>
            <input
              {...NO_AUTO_CAP}
              className="input"
              type="password"
              placeholder={t('auth.placeholder')}
              value={authInput}
              onChange={(e) => setAuthInput(e.target.value)}
              autoFocus
            />
            {authErr && <div style={{ color: 'var(--danger)', fontSize: 13 }}>{authErr}</div>}
            <button className="btn primary" type="submit">{t('auth.unlock')}</button>
          </form>
        </div>
        {quitModals}
      </I18nProvider>
    )
  }

  const showGateway = status?.settings.show_gateway_page ?? false
  const allowKeys = status?.capabilities.allow_key_access ?? false
  const vault = status?.vault

  if (allowKeys && vault && (vault.needs_setup || !vault.unlocked)) {
    return (
      <I18nProvider language={language}>
        <VaultGate
          needsSetup={vault.needs_setup}
          onUnlocked={loadAll}
        />
        {quitModals}
      </I18nProvider>
    )
  }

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

  const buildModelMetaMenuItems = (keyId: string, model: ModelItem): CtxMenuState['items'] => [
    {
      label: t('agent.copyModelMeta'),
      onClick: () => {
        setCopiedModelMeta({
          fromName: model.id,
          context_window: model.context_window,
          max_tokens: model.max_tokens,
          reasoning: model.reasoning,
          input: model.input,
          protocols: model.protocols,
        })
        notify(`Copied metadata from ${model.id}`)
      },
    },
    {
      label: copiedModelMeta ? t('agent.pasteModelMetaFrom', { name: copiedModelMeta.fromName }) : t('agent.pasteModelMeta'),
      disabled: !copiedModelMeta,
      onClick: async () => {
        if (!copiedModelMeta) return
        try {
          await api.updateModelMeta(keyId, {
            model_id: model.id,
            context_window: copiedModelMeta.context_window,
            max_tokens: copiedModelMeta.max_tokens,
            reasoning: copiedModelMeta.reasoning,
            input: copiedModelMeta.input,
            protocols: copiedModelMeta.protocols,
          })
          notify(`Pasted metadata to ${model.id}`)
          loadAll()
        } catch (err) { handleErr(err) }
      },
    },
  ]

  const isMacDesktop = Boolean(
    status?.capabilities.is_desktop &&
    typeof navigator !== 'undefined' &&
    /mac/i.test(navigator.platform || navigator.userAgent),
  )

  return (
    <I18nProvider language={language}>
    <div className={`layout${isMacDesktop ? ' is-mac-desktop' : ''}`}>
      <aside className="sidebar">
        <div className="sidebar-brand"><BrandLogo iconSize={22} fontSize={16} /></div>
        <button className={`nav-item ${tab === 'agents' ? 'active' : ''}`} onClick={() => switchTab('agents')}>
          {t('nav.agents')}
        </button>
        <button className={`nav-item ${tab === 'providers' ? 'active' : ''}`} onClick={() => switchTab('providers')}>
          {t('nav.providers')}
        </button>
        <div className="sidebar-spacer" />
        <button className={`nav-item ${tab === 'activity' ? 'active' : ''}`} onClick={() => switchTab('activity')}>
          {t('nav.activity')}
        </button>
        {showGateway && (
          <button className={`nav-item ${tab === 'gateway' ? 'active' : ''}`} onClick={() => switchTab('gateway')}>
            {t('nav.gateway')}
          </button>
        )}
        <button className={`nav-item ${tab === 'backup' ? 'active' : ''}`} onClick={() => switchTab('backup')}>
          {t('nav.backup')}
        </button>
        <button className={`nav-item ${tab === 'settings' ? 'active' : ''}`} onClick={() => switchTab('settings')}>
          {t('nav.settings')}
        </button>
        <button className={`nav-item ${tab === 'about' ? 'active' : ''}`} onClick={() => switchTab('about')}>
          {t('nav.about')}
        </button>
        <div className="status-pill">
          <span className={`dot ${status?.gateway.running ? 'ok' : 'err'}`} />
          <span>
            {status?.gateway.running ? t('status.running', { port: status.gateway.port }) : t('status.stopped')}
          </span>
        </div>
      </aside>

      <main className="main">
        <div className="main-inner">
        {tab === 'agents' && !selAgentId && (
          <AgentsPage
            agents={agents}
            copiedAgent={copiedAgent}
            onSelect={setSelAgentId}
            onOpenCtxMenu={setCtxMenu}
            onOpenRename={setRenameModal}
            onOpenHistory={setHistoryModalAgent}
            onCopyAgent={(a) => {
              setCopiedAgent({ id: a.id, name: a.name })
              notify(`Copied config of ${a.name}`)
            }}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'agents' && selAgentId && (
          <AgentDetailPage
            agent={agents.find((a) => a.id === selAgentId) || null}
            providers={providers}
            allowKeys={allowKeys}
            homeDir={status?.home_dir}
            onBack={() => setSelAgentId(null)}
            onEditModel={setEditingModel}
            onOpenCtxMenu={setCtxMenu}
            onOpenHistory={setHistoryModalAgent}
            buildModelMetaMenuItems={buildModelMetaMenuItems}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'providers' && !selProvId && (
          <ProvidersPage
            providers={providers}
            allowKeys={allowKeys}
            extStatus={extStatus}
            onOpenPairModal={() => setPairModalOpen(true)}
            onSelect={setSelProvId}
            onSelectKeyAndTest={(pid, kid) => {
              setSelProvId(pid)
              setAutoTestKeyId(kid)
              setSelKeyId(kid)
            }}
            onOpenCtxMenu={setCtxMenu}
            onOpenRename={setRenameModal}
            onEditIcon={setEditingProvIcon}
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
            onSelectKeyAndTest={(kid) => {
              setAutoTestKeyId(kid)
              setSelKeyId(kid)
            }}
            onOpenCtxMenu={setCtxMenu}
            onOpenRename={setRenameModal}
            onEditIcon={setEditingProvIcon}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'providers' && selProvId && selKeyId && (
          <KeyDetailPage
            provider={providers.find((p) => p.id === selProvId) || null}
            keyId={selKeyId}
            autoTest={autoTestKeyId === selKeyId}
            onAutoTestStarted={() => setAutoTestKeyId(null)}
            allowKeys={allowKeys}
            onBack={() => setSelKeyId(null)}
            onBackToProviders={() => {
              setSelKeyId(null)
              setSelProvId(null)
            }}
            onEditModel={setEditingModel}
            onOpenCtxMenu={setCtxMenu}
            buildModelMetaMenuItems={buildModelMetaMenuItems}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'activity' && (
          <ActivityPage entries={activity} agents={agents} onRefresh={() => api.activity().then((r) => setActivity(r.entries || [])).catch(handleErr)} />
        )}
        {tab === 'backup' && (
          <BackupPage
            agents={agents}
            homeDir={status?.home_dir}
            isDesktop={Boolean(status?.capabilities?.is_desktop)}
            vaultInitialized={Boolean(status?.vault?.initialized)}
            onRefreshAll={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'gateway' && status && <GatewayPage status={status} />}
        {tab === 'settings' && status && (
          <SettingsPage
            status={status}
            extStatus={extStatus}
            onOpenPairModal={() => setPairModalOpen(true)}
            appearance={appearance}
            onChangeAppearance={(next) => {
              setAppearance(next)
              try { localStorage.setItem('0key_appearance', next) } catch {}
            }}
            language={language}
            onChangeLanguage={(next) => {
              setLanguage(next)
              try { localStorage.setItem('0key_language', next) } catch {}
            }}
            onRefresh={loadAll}
            onNotify={notify}
            onError={handleErr}
          />
        )}
        {tab === 'about' && (
          <AboutPage status={status} onNotify={notify} />
        )}
        </div>
      </main>

      {pairModalOpen && (
        <ExtensionPairModal
          extStatus={extStatus}
          onClose={() => setPairModalOpen(false)}
          onUpdated={(next) => setExtStatus(next)}
          onNotify={notify}
          onError={handleErr}
        />
      )}

      {ctxMenu && (
        <div className="ctx-menu" style={{ left: ctxMenu.x, top: ctxMenu.y }} onClick={(e) => e.stopPropagation()}>
          {ctxMenu.items.map((item, i) => (
            <button
              key={i}
              className="dropdown-item"
              disabled={item.disabled}
              onClick={() => {
                setCtxMenu(null)
                item.onClick()
              }}
            >
              {item.label}
            </button>
          ))}
        </div>
      )}

      {editingModel && (
        <ModelMetaModal
          state={editingModel}
          onClose={() => setEditingModel(null)}
          onSaved={() => {
            setEditingModel(null)
            loadAll()
          }}
          onError={handleErr}
        />
      )}

      {renameModal && (
        <RenameModal
          state={renameModal}
          onClose={() => setRenameModal(null)}
          onError={handleErr}
        />
      )}

      {editingProvIcon && (
        <ProviderIconModal
          provider={editingProvIcon}
          onClose={() => setEditingProvIcon(null)}
          onSaved={() => {
            setEditingProvIcon(null)
            loadAll()
          }}
          onError={handleErr}
        />
      )}

      {alertModal && (
        <div className="modal-backdrop" onClick={() => setAlertModal(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{alertModal.title}</h2>
            <p style={{ margin: 0 }}>{alertModal.message}</p>
            {alertModal.action && (
              <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>{alertModal.action}</p>
            )}
            <div className="modal-footer">
              {alertModal.detail && (
                <button
                  type="button"
                  className="btn"
                  onClick={() => copyText(alertModal.detail!, () => notify(t('common.copiedError')))}
                >
                  {t('common.copyError')}
                </button>
              )}
              <div style={{ flex: 1 }} />
              <button className="btn primary" onClick={() => setAlertModal(null)}>{t('common.ok')}</button>
            </div>
          </div>
        </div>
      )}

      {quitModals}

      {historyModalAgent && (
        <AgentHistoryModal
          agent={historyModalAgent}
          onClose={() => setHistoryModalAgent(null)}
          onRefresh={loadAll}
          onNotify={notify}
          onError={handleErr}
        />
      )}

      {sysProxyPrompt && (
        <div className="modal-backdrop" onClick={() => setSysProxyPrompt(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{t('settings.sysProxyPromptTitle')}</h2>
            <p style={{ margin: 0 }}>
              {t('settings.sysProxyPromptBody', { url: sysProxyPrompt.url })}
            </p>
            <div className="modal-footer">
              <button
                type="button"
                className="btn ghost"
                onClick={async () => {
                  setSysProxyPrompt(null)
                  try {
                    await api.updateSettings({ system_proxy_prompt_muted: true })
                    loadAll()
                  } catch (e) { handleErr(e) }
                }}
              >
                {t('settings.sysProxyDontRemind')}
              </button>
              <div style={{ flex: 1 }} />
              <button type="button" className="btn" onClick={() => setSysProxyPrompt(null)}>
                {t('settings.sysProxyNotNow')}
              </button>
              <button
                type="button"
                className="btn primary"
                onClick={async () => {
                  const sp = sysProxyPrompt
                  setSysProxyPrompt(null)
                  try {
                    await api.updateSettings({
                      proxy_enabled: true,
                      proxy_url: sp.url,
                      ...(sp.username ? { proxy_username: sp.username } : {}),
                    })
                    loadAll()
                  } catch (e) { handleErr(e) }
                }}
              >
                {t('settings.sysProxyApply')}
              </button>
            </div>
          </div>
        </div>
      )}

      {toast && (
        <div className="toast">
          <span>{toast.text}</span>
          {toast.backupId && (
            <button onClick={() => undoBackup(toast.backupId!)}>{t('common.undo')}</button>
          )}
          <button onClick={() => setToast(null)}>{t('agent.dismissWarning')}</button>
        </div>
      )}
    </div>
    </I18nProvider>
  )
}

function AgentsPage({
  agents,
  copiedAgent,
  onSelect,
  onOpenCtxMenu,
  onOpenRename,
  onOpenHistory,
  onCopyAgent,
  onRefresh,
  onNotify,
  onError,
}: {
  agents: AgentItem[]
  copiedAgent: { id: string; name: string } | null
  onSelect: (id: string) => void
  onOpenCtxMenu: (m: CtxMenuState) => void
  onOpenRename: (m: RenameModalState) => void
  onOpenHistory: (a: AgentItem) => void
  onCopyAgent: (a: AgentItem) => void
  onRefresh: () => void
  onNotify: (msg: string, bak?: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [showHidden, setShowHidden] = useState(false)
  const [adding, setAdding] = useState(false)
  const [newType, setNewType] = useState(AGENT_TYPES[0])
  const [newName, setNewName] = useState('')
  const [newPath, setNewPath] = useState('')
  const [newProtocols, setNewProtocols] = useState<string[]>([...ALL_PROTOCOLS])
  const [dragIdx, setDragIdx] = useState<number | null>(null)
  const [overIdx, setOverIdx] = useState<number | null>(null)

  const visible = agents.filter((a) => !a.hidden)
  const hidden = agents.filter((a) => a.hidden)

  // Count distinct profiles per agent name across ALL agents (including hidden & unmanaged).
  const profilesByName = useMemo(() => {
    const m = new Map<string, Set<string>>()
    for (const a of agents) {
      if (!m.has(a.name)) m.set(a.name, new Set())
      m.get(a.name)!.add(a.profile || '')
    }
    return m
  }, [agents])

  const formatAgentDisplayName = (a: AgentItem) => {
    const count = profilesByName.get(a.name)?.size || 0
    if (a.profile && count > 1) {
      return `${a.name} (${a.profile})`
    }
    return a.name
  }

  // Auto-scan when opening the Agents page (only reads files if new paths appear).
  useEffect(() => {
    let cancelled = false
    api.scanAgents()
      .then((res) => {
        if (cancelled) return
        const added = res.added?.length || 0
        const moved = res.moved?.length || 0
        if (added > 0 || moved > 0) {
          onRefresh()
          if (added > 0) {
            onNotify(`Found ${added} new ${added === 1 ? 'agent' : 'agents'}`)
          }
        }
      })
      .catch(() => {})
    return () => { cancelled = true }
  }, [])

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault()
    try {
      await api.addAgent({
        type: newType,
        name: newName.trim() || newType,
        config_path: newType === 'other' ? '' : newPath.trim(),
        ...(newType === 'other' ? { protocols: newProtocols } : {}),
      })
      setAdding(false)
      setNewName('')
      setNewPath('')
      setNewProtocols([...ALL_PROTOCOLS])
      onRefresh()
    } catch (err) { onError(err) }
  }

  const toggleManaged = async (a: AgentItem) => {
    try {
      const res = await api.updateAgent(a.id, { managed: !a.managed })
      const hint = res.apply_result?.effect_hint ? ` · ${res.apply_result.effect_hint}` : ''
      onNotify(`${!a.managed ? 'Enabled' : 'Disabled'} ${a.name}${hint}`, res.apply_result?.backup_id)
      onRefresh()
    } catch (err) { onError(err) }
  }

  const toggleHidden = async (a: AgentItem) => {
    try {
      await api.updateAgent(a.id, { hidden: !a.hidden })
      onRefresh()
    } catch (err) { onError(err) }
  }

  const handleDrop = async (targetIdx: number) => {
    if (dragIdx === null || dragIdx === targetIdx) {
      setDragIdx(null)
      setOverIdx(null)
      return
    }
    const reorderedVisible = reorderList(visible, dragIdx, targetIdx)
    const ids = [...reorderedVisible.map((a) => a.id), ...hidden.map((a) => a.id)]
    setDragIdx(null)
    setOverIdx(null)
    try {
      await api.reorderAgents(ids)
      onRefresh()
    } catch (e) { onError(e) }
  }

  const buildAgentMenuItems = (a: AgentItem): CtxMenuState['items'] => {
    const items: CtxMenuState['items'] = [
      {
        label: t('common.rename'),
        onClick: () =>
          onOpenRename({
            title: t('agents.renameAgent'),
            name: a.name,
            onSubmit: async (nextName) => {
              await api.updateAgent(a.id, { name: nextName })
              onRefresh()
            },
          }),
      },
      {
        label: t('common.history'),
        onClick: () => onOpenHistory(a),
      },
      {
        label: t('agents.copyConfig'),
        onClick: () => onCopyAgent(a),
      },
      {
        label: copiedAgent ? t('agents.pasteMergeFrom', { name: copiedAgent.name }) : t('agents.pasteMerge'),
        disabled: !copiedAgent || copiedAgent.id === a.id,
        onClick: async () => {
          if (!copiedAgent) return
          try {
            const res = await api.mergeModels(a.id, copiedAgent.id)
            const hint = res.apply_result?.effect_hint ? ` · ${res.apply_result.effect_hint}` : ''
            onNotify(`Merged ${res.added} model(s) into ${a.name}${hint}`, res.apply_result?.backup_id)
            onRefresh()
          } catch (err) { onError(err) }
        },
      },
      {
        label: t('common.hide'),
        onClick: () => toggleHidden(a),
      },
    ]
    if (a.can_delete ?? a.source === 'manual') {
      items.push({
        label: t('agents.deleteAgent'),
        onClick: async () => {
          try {
            await api.deleteAgent(a.id)
            onRefresh()
          } catch (err) { onError(err) }
        },
      })
    }
    return items
  }

  const onAgentContextMenu = (e: React.MouseEvent, a: AgentItem) => {
    e.preventDefault()
    onOpenCtxMenu({ x: e.clientX, y: e.clientY, items: buildAgentMenuItems(a) })
  }

  return (
    <div>
      <div className="header">
        <h1>{t('agents.title')}</h1>
        <div className="row-actions">
          <button className="btn primary" onClick={() => setAdding(!adding)}>{t('common.addPlus')}</button>
        </div>
      </div>

      {adding && (
        <div className="modal-backdrop" onClick={() => setAdding(false)}>
          <form className="modal" onSubmit={handleAdd} onClick={(e) => e.stopPropagation()}>
            <h2>{t('agents.addTitle')}</h2>
            <div className="field-group">
              <div className="field-label"><span>{t('agents.agentType')}</span></div>
              <div className="agent-type-grid">
                {AGENT_TYPES.map((at) => (
                  <button
                    key={at}
                    type="button"
                    className={`agent-type-option ${newType === at ? 'selected' : ''}`}
                    onClick={() => {
                      setNewType(at)
                      if (at === 'other') setNewPath('')
                    }}
                  >
                    <AgentIcon type={at} />
                    <span>{at === 'other' ? 'Other' : at}</span>
                  </button>
                ))}
              </div>
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('agents.name')}</span></div>
              <input {...NO_AUTO_CAP} className="input" placeholder={newType === 'other' ? 'e.g. my-tool' : newType} value={newName} onChange={(e) => setNewName(e.target.value)} autoFocus />
            </div>
            {newType === 'other' ? (
              <>
                <div className="field-group">
                  <div className="field-label"><span>{t('modelMeta.protocols')}</span></div>
                  <div className="form-row">
                    {ALL_PROTOCOLS.map((p) => (
                      <label key={p} style={{ display: 'flex', alignItems: 'center', gap: 5, fontSize: 13 }}>
                        <input
                          type="checkbox"
                          checked={newProtocols.includes(p)}
                          onChange={() =>
                            setNewProtocols((prev) =>
                              prev.includes(p)
                                ? prev.length > 1 ? prev.filter((x) => x !== p) : prev
                                : [...prev, p],
                            )
                          }
                        />
                        {p}
                      </label>
                    ))}
                  </div>
                </div>
                <div className="row-sub" style={{ whiteSpace: 'normal' }}>
                  {t('agents.configPathManualHint')}
                </div>
              </>
            ) : (
              <div className="field-group">
                <div className="field-label"><span>{t('agents.configPath')}</span></div>
                <input {...NO_AUTO_CAP} className="input mono" placeholder={t('agent.configPathPlaceholder')} value={newPath} onChange={(e) => setNewPath(e.target.value)} />
              </div>
            )}
            <div className="modal-footer">
              <button type="button" className="btn" onClick={() => setAdding(false)}>{t('common.cancel')}</button>
              <button type="submit" className="btn primary">{t('common.add')}</button>
            </div>
          </form>
        </div>
      )}

      <div className="row-list">
        {visible.length === 0 && (
          <div className="row"><span className="row-sub">{t('agents.noVisible')}</span></div>
        )}
        {visible.map((a, idx) => (
          <div
            key={a.id}
            className={`row clickable ${overIdx === idx ? 'drag-over' : ''}`}
            draggable
            onDragStart={() => setDragIdx(idx)}
            onDragOver={(e) => { e.preventDefault(); setOverIdx(idx) }}
            onDragLeave={() => setOverIdx(null)}
            onDrop={() => handleDrop(idx)}
            onContextMenu={(e) => onAgentContextMenu(e, a)}
            onClick={() => onSelect(a.id)}
          >
            <div className="row-left">
              <span className="drag-handle" data-tip={t('common.dragToReorder')} onClick={(e) => e.stopPropagation()}>⋮⋮</span>
              <AgentIcon type={a.type} />
              <div className="row-main">
                <div className="row-title">
                  <span>{formatAgentDisplayName(a)}</span>
                </div>
                {a.default_model_display && (
                  <div className="row-sub">
                    {a.default_model_display}
                    {a.default_model_group ? ` · ${a.default_model_group}` : ''}
                  </div>
                )}
              </div>
            </div>
            <div className="row-actions" onClick={(e) => e.stopPropagation()}>
              {a.managed && a.issues_count > 0 && (
                <button
                  type="button"
                  className="switch-issue-btn"
                  data-tip={t('agents.issuesCount', { count: a.issues_count })}
                  aria-label={t('agents.issuesCount', { count: a.issues_count })}
                  onClick={() => onSelect(a.id)}
                >
                  ⚠
                </button>
              )}
              <div className="switch-wrap">
                <button
                  type="button"
                  role="switch"
                  aria-checked={a.managed}
                  aria-label={a.managed ? t('agents.managed') : t('agents.unmanaged')}
                  data-tip={a.managed ? t('agents.managed') : t('agents.unmanaged')}
                  className={`switch ${a.managed ? 'on' : ''}`}
                  onClick={() => toggleManaged(a)}
                >
                  <span className="switch-thumb" />
                </button>
              </div>
              <button
                className="btn ellipsis"
                aria-label={t('common.moreActions')}
                onClick={(e) => {
                  e.stopPropagation()
                  const pos = menuPosFromButton(e.currentTarget)
                  onOpenCtxMenu({ ...pos, items: buildAgentMenuItems(a) })
                }}
              >
                ⋯
              </button>
            </div>
          </div>
        ))}
      </div>

      {hidden.length > 0 && (
        <div className="section">
          <button className="btn ghost" onClick={() => setShowHidden(!showHidden)}>
            {showHidden ? '▾' : '▸'} {t('agents.hiddenSection', { count: hidden.length })}
          </button>
          {showHidden && (
            <div className="row-list" style={{ marginTop: 8 }}>
              {hidden.map((a) => (
                <div key={a.id} className="row">
                  <div className="row-left">
                    <AgentIcon type={a.type} />
                    <div className="row-main">
                      <div className="row-title">{formatAgentDisplayName(a)}</div>
                    </div>
                  </div>
                  <div className="row-actions">
                    {(a.can_delete ?? a.source === 'manual') && (
                      <button
                        className="btn ghost"
                        onClick={async () => {
                          try {
                            await api.deleteAgent(a.id)
                            onRefresh()
                          } catch (err) { onError(err) }
                        }}
                      >
                        {t('common.delete')}
                      </button>
                    )}
                    <button className="btn" onClick={() => toggleHidden(a)}>{t('common.restore')}</button>
                  </div>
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
  providers,
  allowKeys,
  homeDir,
  onBack,
  onEditModel,
  onOpenCtxMenu,
  onOpenHistory,
  buildModelMetaMenuItems,
  onRefresh,
  onNotify,
  onError,
}: {
  agent: AgentItem | null
  providers: ProviderItem[]
  allowKeys: boolean
  homeDir?: string
  onBack: () => void
  onEditModel: (m: EditingModelState) => void
  onOpenCtxMenu: (m: CtxMenuState) => void
  onOpenHistory: (a: AgentItem) => void
  buildModelMetaMenuItems: (keyId: string, model: ModelItem) => CtxMenuState['items']
  onRefresh: () => void
  onNotify: (msg: string, bak?: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [doctor, setDoctor] = useState<DoctorReport | null>(null)
  const [search, setSearch] = useState('')
  const [configPath, setConfigPath] = useState(agent?.config_path_display || shortenHome(agent?.config_path || '', homeDir))
  const [revealedKey, setRevealedKey] = useState<string | null>(null)
  const [showHiddenModels, setShowHiddenModels] = useState(false)
  const [showAdvanced, setShowAdvanced] = useState(false)
  const [sessionDismissed, setSessionDismissed] = useState<string[]>([])
  const [dismissingIssue, setDismissingIssue] = useState<DoctorIssue | null>(null)
  const [dragIdx, setDragIdx] = useState<number | null>(null)
  const [overIdx, setOverIdx] = useState<number | null>(null)
  const [testingKey, setTestingKey] = useState<string | null>(null)

  useEffect(() => {
    setConfigPath(agent?.config_path_display || shortenHome(agent?.config_path || '', homeDir))
    setRevealedKey(null)
    if (agent) {
      api.doctorAgent(agent.id).then(setDoctor).catch(() => {})
    }
  }, [agent?.id, agent?.config_path, agent?.models?.length, agent?.default_model?.model_id, agent?.dismissed_warnings?.length])

  const allCompatible = useMemo(() => {
    if (!agent) return []
    const allowed = new Set(agent.allowed_protocols)
    const list: {
      ref: ModelRef
      uid: string
      providerName: string
      providerIcon?: ProviderIcon
      keyName: string
      keyGroup?: string
      model: ModelItem
    }[] = []
    for (const p of providers) {
      if (p.disabled) continue
      for (const k of p.keys) {
        if (k.disabled) continue
        for (const m of k.models) {
          if (!m.enabled) continue
          if (!m.protocols.some((pr) => allowed.has(pr))) continue
          list.push({
            ref: { key_id: k.id, model_id: m.id },
            uid: `${k.id}/${m.id}`,
            providerName: p.name,
            providerIcon: p.icon,
            keyName: k.name,
            keyGroup: k.group,
            model: m,
          })
        }
      }
    }
    // Keep natural provider/key/model order unless the user explicitly reordered via drag-and-drop.
    if (agent.model_order && agent.model_order.length > 0) {
      const orderMap = new Map<string, number>()
      agent.model_order.forEach((r, i) => orderMap.set(`${r.key_id}/${r.model_id}`, i))
      list.sort((a, b) => {
        const ia = orderMap.has(a.uid) ? orderMap.get(a.uid)! : Number.MAX_SAFE_INTEGER
        const ib = orderMap.has(b.uid) ? orderMap.get(b.uid)! : Number.MAX_SAFE_INTEGER
        return ia - ib
      })
    }
    return list
  }, [agent, providers])

  if (!agent) return null

  const isOther = agent.type === 'other'
  const hiddenSet = new Set((agent.hidden_models || []).map((r) => `${r.key_id}/${r.model_id}`))
  const q = search.trim().toLowerCase()
  const visibleModels = allCompatible.filter((m) => {
    if (!isOther && hiddenSet.has(m.uid)) return false
    if (q && !`${m.providerName}/${m.keyName}/${m.keyGroup || ''}/${m.model.id}`.toLowerCase().includes(q)) return false
    return true
  })
  const hiddenModels = isOther ? [] : allCompatible.filter((m) => hiddenSet.has(m.uid))

  const isDefault = (ref: ModelRef) =>
    !isOther && agent.default_model?.key_id === ref.key_id && agent.default_model?.model_id === ref.model_id

  const toggleAllowedModel = async (ref: ModelRef) => {
    const uid = `${ref.key_id}/${ref.model_id}`
    const currentlyAllowed = !hiddenSet.has(uid)
    await toggleHideModel(ref, currentlyAllowed)
  }

  const switchModel = async (ref: ModelRef) => {
    try {
      const res = await api.updateAgent(agent.id, { default_model: ref })
      const hint = res.apply_result?.effect_hint ? ` · ${res.apply_result.effect_hint}` : ''
      onNotify(`Switched ${agent.name} to ${ref.model_id}${hint}`, res.apply_result?.backup_id)
      onRefresh()
    } catch (e) { onError(e) }
  }

  const toggleHideModel = async (ref: ModelRef, hide: boolean) => {
    const cur = agent.hidden_models || []
    const uid = `${ref.key_id}/${ref.model_id}`
    const next = hide
      ? [...cur.filter((r) => `${r.key_id}/${r.model_id}` !== uid), ref]
      : cur.filter((r) => `${r.key_id}/${r.model_id}` !== uid)
    try {
      const res = await api.updateAgent(agent.id, { hidden_models: next })
      if (res.apply_result?.backup_id) {
        onNotify(hide ? `Hidden ${ref.model_id}` : `Restored ${ref.model_id}`, res.apply_result.backup_id)
      }
      onRefresh()
    } catch (e) { onError(e) }
  }

  const testModel = async (keyId: string, model: ModelItem) => {
    const uid = `${keyId}/${model.id}`
    setTestingKey(uid)
    try {
      const res = await api.testModel(keyId, model.id)
      if (res.ok) {
        onNotify(`${model.id}: OK (${res.status_code}, ${res.latency_ms}ms)`)
      } else {
        onNotify(`${model.id}: Failed (${res.status_code || 'err'}) ${res.error || ''}`)
      }
    } catch (e) {
      onError(e)
    } finally {
      setTestingKey(null)
    }
  }

  const handleModelDrop = async (targetIdx: number) => {
    if (dragIdx === null || dragIdx === targetIdx) {
      setDragIdx(null)
      setOverIdx(null)
      return
    }
    const reordered = reorderList(visibleModels, dragIdx, targetIdx)
    setDragIdx(null)
    setOverIdx(null)
    try {
      await api.updateAgent(agent.id, { model_order: reordered.map((m) => m.ref) })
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

  const toggleGatewayKeyReveal = async () => {
    if (revealedKey) {
      setRevealedKey(null)
      return
    }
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

  return (
    <div>
      <BreadcrumbNav
        items={[
          { label: t('nav.agents'), onClick: onBack },
          { label: agent.profile ? `${agent.name} (${agent.profile})` : agent.name },
        ]}
      />
      <div className="header">
        <div className="breadcrumb">
          <AgentIcon type={agent.type} />
          <InlineEditable
            value={agent.name}
            onSave={async (nextName) => {
              try {
                await api.updateAgent(agent.id, { name: nextName })
                onRefresh()
              } catch (e) { onError(e) }
            }}
          />
          {agent.profile && <span className="badge">{agent.profile}</span>}
        </div>
      </div>

      {(() => {
        const visibleIssues = (doctor?.issues || []).filter((iss) => !sessionDismissed.includes(iss.code))
        if (visibleIssues.length === 0) return null
        return (
          <div className="banner">
            {visibleIssues.map((iss, i) => {
              const fix = uiDoctorFix(iss, t)
              const msg = uiDoctorMessage(iss, t)
              return (
                <div
                  key={iss.code + i}
                  style={{
                    display: 'flex',
                    alignItems: 'flex-start',
                    justifyContent: 'space-between',
                    gap: 10,
                    marginBottom: i < visibleIssues.length - 1 ? 8 : 0,
                  }}
                >
                  <div style={{ minWidth: 0 }}>
                    <strong>{iss.severity === 'error' ? '✗' : '⚠'} {msg}</strong>
                    {fix && <div className="row-sub" style={{ whiteSpace: 'normal' }}>{t('doctor.fixPrefix', { fix })}</div>}
                  </div>
                  <button
                    type="button"
                    className="btn ellipsis"
                    style={{ width: 24, height: 24, fontSize: 14, flexShrink: 0 }}
                    aria-label={t('agent.dismissWarning')}
                    data-tip={t('agent.dismissWarning')}
                    onClick={() => setDismissingIssue(iss)}
                  >
                    ×
                  </button>
                </div>
              )
            })}
          </div>
        )
      })()}

      {isOther && (
        <div className="section" style={{ marginTop: 0, marginBottom: 16 }}>
          <div className="row-list">
            <div className="row">
              <div className="row-main">
                <div className="row-title">{t('modelMeta.protocols')}</div>
              </div>
              <div className="form-row">
                {ALL_PROTOCOLS.map((p) => {
                  const checked = agent.allowed_protocols.includes(p)
                  return (
                    <label key={p} style={{ display: 'flex', alignItems: 'center', gap: 5, fontSize: 13 }}>
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={async () => {
                          const next = checked
                            ? agent.allowed_protocols.filter((x) => x !== p)
                            : [...agent.allowed_protocols, p]
                          if (next.length === 0) return
                          try {
                            await api.updateAgent(agent.id, { protocols: next })
                            onRefresh()
                          } catch (e) { onError(e) }
                        }}
                      />
                      {p}
                    </label>
                  )
                })}
              </div>
            </div>
          </div>
        </div>
      )}

      <div className="section" style={{ marginTop: 0 }}>
        <div className="header" style={{ marginBottom: 10 }}>
          <h3 className="section-title" style={{ margin: 0 }}>{t('agent.selectModels')}</h3>
          <input {...NO_AUTO_CAP} className="input" placeholder={t('agent.searchModels')} value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>

        <div className="row-list">
          {visibleModels.length === 0 && (
            <div className="row">
              <span className="row-sub">{t('agent.noModels')}</span>
            </div>
          )}
          {visibleModels.map((m, idx) => {
            const active = isDefault(m.ref)
            const buildRowMenu = (): CtxMenuState['items'] => [
              {
                label: t('common.test'),
                onClick: () => testModel(m.ref.key_id, m.model),
              },
              {
                label: t('agent.editModelMeta'),
                onClick: () => onEditModel({ keyId: m.ref.key_id, providerName: m.providerName, keyName: m.keyName, model: m.model }),
              },
              ...buildModelMetaMenuItems(m.ref.key_id, m.model),
            ]
            return (
              <div
                key={m.uid}
                className={`row ${overIdx === idx ? 'drag-over' : ''}`}
                draggable
                onDragStart={() => setDragIdx(idx)}
                onDragOver={(e) => { e.preventDefault(); setOverIdx(idx) }}
                onDragLeave={() => setOverIdx(null)}
                onDrop={() => handleModelDrop(idx)}
                onContextMenu={(e) => {
                  e.preventDefault()
                  onOpenCtxMenu({ x: e.clientX, y: e.clientY, items: buildRowMenu() })
                }}
              >
                <div className="row-left">
                  <span className="drag-handle" data-tip="Drag to reorder">⋮⋮</span>
                  <ProviderIconBadge provider={{ name: m.providerName, icon: m.providerIcon }} size={30} />
                  <div className="row-main">
                    <div className="row-title">
                      <button
                        className="link-btn mono"
                        onClick={() => onEditModel({ keyId: m.ref.key_id, providerName: m.providerName, keyName: m.keyName, model: m.model })}
                      >
                        {m.providerName}/{m.model.id}
                      </button>
                      {testingKey === m.uid && <span className="badge">Testing...</span>}
                    </div>
                    <div className="row-sub">
                      {m.keyName}
                      {m.keyGroup ? ` · ${m.keyGroup}` : ''}
                    </div>
                  </div>
                </div>

                <div className="row-actions" onClick={(e) => e.stopPropagation()}>
                  {isOther ? (
                    <button
                      type="button"
                      role="switch"
                      aria-checked={!hiddenSet.has(m.uid)}
                      aria-label={!hiddenSet.has(m.uid) ? t('agent.allowed') : t('agent.disabled')}
                      data-tip={!hiddenSet.has(m.uid) ? t('agent.allowed') : t('agent.disabled')}
                      className={`switch ${!hiddenSet.has(m.uid) ? 'on' : ''}`}
                      onClick={() => toggleAllowedModel(m.ref)}
                    >
                      <span className="switch-thumb" />
                    </button>
                  ) : (
                    <div className="row-primary-slot">
                      {active ? (
                        <span className="in-use-indicator">
                          <span className="dot ok" />
                          {t('agent.inUse')}
                        </span>
                      ) : (
                        <button
                          type="button"
                          className="play-btn"
                          aria-label={t('agent.switchTo')}
                          data-tip={t('agent.switchTo')}
                          onClick={() => switchModel(m.ref)}
                        >
                          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <polygon points="6 3 20 12 6 21 6 3" />
                          </svg>
                        </button>
                      )}
                    </div>
                  )}
                  <button
                    className="btn ellipsis"
                    aria-label={t('common.moreActions')}
                    onClick={(e) => {
                      e.stopPropagation()
                      const pos = menuPosFromButton(e.currentTarget)
                      onOpenCtxMenu({ ...pos, items: buildRowMenu() })
                    }}
                  >
                    ⋯
                  </button>
                </div>
              </div>
            )
          })}
        </div>

        {hiddenModels.length > 0 && (
          <div style={{ marginTop: 10 }}>
            <button className="btn ghost" onClick={() => setShowHiddenModels(!showHiddenModels)}>
              {showHiddenModels ? '▾' : '▸'} {t('agent.hiddenModels', { count: hiddenModels.length })}
            </button>
            {showHiddenModels && (
              <div className="row-list" style={{ marginTop: 6 }}>
                {hiddenModels.map((m) => (
                  <div key={m.uid} className="row">
                    <div className="row-main">
                      <div className="row-title mono">{m.providerName}/{m.model.id}</div>
                      <div className="row-sub">{m.keyName}</div>
                    </div>
                    <button className="btn" onClick={() => toggleHideModel(m.ref, false)}>{t('common.restore')}</button>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      <div className="section">
        <div style={{ marginBottom: 12 }}>
          <button className="btn" onClick={() => onOpenHistory(agent)}>
            {t('common.history')}
          </button>
        </div>
        <button className="btn ghost" onClick={() => setShowAdvanced(!showAdvanced)}>
          {showAdvanced ? '▾' : '▸'} {t('agent.advanced')}
        </button>
        {showAdvanced && (
          <div className="card-form" style={{ marginTop: 8 }}>
            {!isOther && (
              <div className="field-group">
                <h3 className="section-title" style={{ margin: 0 }}>{t('agent.configPathLabel')}</h3>
                <div className="form-row">
                  <input
                    {...NO_AUTO_CAP}
                    className="input mono"
                    style={{ flex: 1 }}
                    placeholder={t('agent.configPathPlaceholder')}
                    value={configPath}
                    onChange={(e) => setConfigPath(e.target.value)}
                  />
                  <button className="btn" onClick={saveConfigPath}>{t('common.save')}</button>
                </div>
              </div>
            )}

            <div className="field-group">
              <h3 className="section-title" style={{ margin: 0 }}>{t('agent.gatewayKey')}</h3>
              <div className="form-row">
                <span
                  className="mono inline-editable"
                  data-tip={revealedKey ? t('common.clickToHide') : t('common.clickToReveal')}
                  onClick={toggleGatewayKeyReveal}
                >
                  {revealedKey || agent.gateway_key_masked || t('agent.notGeneratedYet')}
                </span>
                <button className="btn" onClick={rotateKey}>{t('agent.rotateKey')}</button>
              </div>
            </div>

            {(agent.dismissed_warnings?.length || 0) > 0 && (
              <div className="field-group">
                <h3 className="section-title" style={{ margin: 0 }}>{t('agent.dismissedWarnings')}</h3>
                <div className="form-row">
                  <button
                    type="button"
                    className="btn"
                    onClick={async () => {
                      try {
                        await api.updateAgent(agent.id, { dismissed_warnings: [] })
                        setSessionDismissed([])
                        onRefresh()
                      } catch (e) { onError(e) }
                    }}
                  >
                    {t('agent.resetDismissedWarnings', { count: agent.dismissed_warnings!.length })}
                  </button>
                </div>
              </div>
            )}
          </div>
        )}
      </div>

      {dismissingIssue && (
        <div className="modal-backdrop" onClick={() => setDismissingIssue(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{t('doctor.hideWarningTitle')}</h2>
            <p style={{ margin: 0 }}>{uiDoctorMessage(dismissingIssue, t)}</p>
            <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>
              {t('doctor.hideWarningDesc', { name: agent.name })}
            </p>
            <div className="modal-footer">
              <button type="button" className="btn" onClick={() => setDismissingIssue(null)}>
                {t('common.cancel')}
              </button>
              <button
                type="button"
                className="btn"
                onClick={() => {
                  const code = dismissingIssue.code
                  setSessionDismissed((prev) => (prev.includes(code) ? prev : [...prev, code]))
                  setDismissingIssue(null)
                }}
              >
                {t('doctor.hideForNow')}
              </button>
              <button
                type="button"
                className="btn primary"
                onClick={async () => {
                  const code = dismissingIssue.code
                  const cur = agent.dismissed_warnings || []
                  const next = cur.includes(code) ? cur : [...cur, code]
                  setDismissingIssue(null)
                  try {
                    await api.updateAgent(agent.id, { dismissed_warnings: next })
                    onRefresh()
                  } catch (e) { onError(e) }
                }}
              >
                {t('agent.dontShowAgain')}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

function ProvidersPage({
  providers,
  allowKeys,
  extStatus,
  onOpenPairModal,
  onSelect,
  onSelectKeyAndTest,
  onOpenCtxMenu,
  onOpenRename,
  onEditIcon,
  onRefresh,
  onNotify,
  onError,
}: {
  providers: ProviderItem[]
  allowKeys: boolean
  extStatus: ExtensionStatus | null
  onOpenPairModal: () => void
  onSelect: (id: string) => void
  onSelectKeyAndTest: (provId: string, keyId: string) => void
  onOpenCtxMenu: (m: CtxMenuState) => void
  onOpenRename: (m: RenameModalState) => void
  onEditIcon: (p: ProviderItem) => void
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const [saving, setSaving] = useState(false)
  const [importing, setImporting] = useState(false)
  const [importModalOpen, setImportModalOpen] = useState(false)
  const [importText, setImportText] = useState('')
  const [importHint, setImportHint] = useState('')
  const [importErr, setImportErr] = useState('')
  const [testPrompt, setTestPrompt] = useState<{
    providerId: string
    providerName: string
    keyId: string
    keyName: string
    providerMerged: boolean
    keyMerged: boolean
    modelsAdded: number
    modelsTotal: number
  } | null>(null)
  const [showDisabled, setShowDisabled] = useState(false)
  const [dragIdx, setDragIdx] = useState<number | null>(null)
  const [overIdx, setOverIdx] = useState<number | null>(null)

  const enabledProviders = providers.filter((p) => !p.disabled)
  const disabledProviders = providers.filter((p) => p.disabled)

  const runImport = async (rawText: string) => {
    setImporting(true)
    setImportErr('')
    try {
      const res = await api.importProvider({ text: rawText })
      setImportModalOpen(false)
      setImportText('')
      setImportHint('')
      onRefresh()
      setTestPrompt({
        providerId: res.provider.id,
        providerName: res.provider.name,
        keyId: res.key.id,
        keyName: res.key.name,
        providerMerged: res.provider_merged,
        keyMerged: res.key_merged,
        modelsAdded: res.models_added,
        modelsTotal: res.models_total,
      })
    } catch (err) {
      if (importModalOpen) {
        setImportErr(err instanceof Error ? err.message : String(err))
      } else {
        onError(err)
      }
    } finally {
      setImporting(false)
    }
  }

  const handleImportFromClipboard = async () => {
    setImportErr('')
    if (!navigator.clipboard?.readText) {
      setImportHint(t('providers.clipUnavailable'))
      setImportText('')
      setImportModalOpen(true)
      return
    }
    try {
      const clip = await navigator.clipboard.readText()
      const parsed = parseImportText(clip)
      if (!parsed) {
        setImportHint(t('providers.clipNoMatch'))
        setImportText('')
        setImportModalOpen(true)
        return
      }
      await runImport(clip)
    } catch {
      setImportHint(t('providers.clipDenied'))
      setImportText('')
      setImportModalOpen(true)
    }
  }

  const handleImportModalSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!parseImportText(importText)) {
      setImportErr(t('providers.invalidJson'))
      return
    }
    await runImport(importText)
  }

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const res = await api.addProvider(name.trim(), url.trim())
      setAdding(false)
      setName('')
      setUrl('')
      if (res.upgraded_to_https) {
        onNotify(`Upgraded to HTTPS (${displayURL(res.provider.url)})`)
      }
      onRefresh()
    } catch (err) {
      onError(err)
    } finally {
      setSaving(false)
    }
  }

  const handleDrop = async (targetIdx: number) => {
    if (dragIdx === null || dragIdx === targetIdx) {
      setDragIdx(null)
      setOverIdx(null)
      return
    }
    const nextEnabled = reorderList(enabledProviders, dragIdx, targetIdx)
    const ids = [...nextEnabled.map((p) => p.id), ...disabledProviders.map((p) => p.id)]
    setDragIdx(null)
    setOverIdx(null)
    try {
      await api.reorderProviders(ids)
      onRefresh()
    } catch (e) { onError(e) }
  }

  const toggleProviderDisabled = async (p: ProviderItem) => {
    try {
      await api.updateProvider(p.id, { disabled: !p.disabled })
      onRefresh()
    } catch (err) { onError(err) }
  }

  const buildProvMenu = (p: ProviderItem): CtxMenuState['items'] => [
    {
      label: t('common.rename'),
      onClick: () =>
        onOpenRename({
          title: t('providers.renameProvider'),
          name: p.name,
          onSubmit: async (nextName) => {
            await api.updateProvider(p.id, { name: nextName })
            onRefresh()
          },
        }),
    },
    {
      label: t('providers.editIcon'),
      onClick: () => onEditIcon(p),
    },
    {
      label: p.disabled ? t('providers.enableProvider') : t('providers.disableProvider'),
      onClick: () => toggleProviderDisabled(p),
    },
    {
      label: t('providers.deleteProvider'),
      onClick: async () => {
        try {
          await api.deleteProvider(p.id)
          onRefresh()
        } catch (err) { onError(err) }
      },
    },
  ]

  return (
    <div>
      <div className="header">
        <h1>{t('providers.title')}</h1>
        <div className="row-actions">
          <button className="btn" onClick={onOpenPairModal}>
            {extStatus && extStatus.paired_count > 0 && <span className="ext-dot" />}
            {t('ext.pairBtn')}
          </button>
          <button className="btn" disabled={importing} onClick={handleImportFromClipboard}>
            {importing ? t('common.importing') : t('providers.importClipboard')}
          </button>
          <button className="btn primary" onClick={() => setAdding(!adding)}>{t('common.addPlus')}</button>
        </div>
      </div>
      {importModalOpen && (
        <div className="modal-backdrop" onClick={() => !importing && setImportModalOpen(false)}>
          <form className="modal" onSubmit={handleImportModalSubmit} onClick={(e) => e.stopPropagation()}>
            <h2>{t('providers.importTitle')}</h2>
            {importHint && (
              <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>{importHint}</p>
            )}
            <div className="field-group">
              <div className="field-label"><span>{t('providers.pasteJsonLabel')}</span></div>
              <textarea
                {...NO_AUTO_CAP}
                className="input mono"
                rows={5}
                style={{ width: '100%', resize: 'vertical' }}
                placeholder='{"_type":"newapi_channel_conn","key":"sk-...","url":"https://..."}'
                value={importText}
                onChange={(e) => {
                  setImportText(e.target.value)
                  if (importErr) setImportErr('')
                }}
                required
                autoFocus
              />
            </div>
            {importErr && (
              <p style={{ margin: 0, color: 'var(--danger)', fontSize: 13 }}>{importErr}</p>
            )}
            <div className="modal-footer">
              <button type="button" className="btn" disabled={importing} onClick={() => setImportModalOpen(false)}>{t('common.cancel')}</button>
              <button type="submit" className="btn primary" disabled={importing || !importText.trim()}>
                {importing ? t('common.importing') : t('common.import')}
              </button>
            </div>
          </form>
        </div>
      )}
      {testPrompt && (
        <div className="modal-backdrop" onClick={() => setTestPrompt(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{t('testPrompt.title')}</h2>
            <p style={{ margin: 0 }}>
              {testPrompt.keyMerged
                ? t('testPrompt.bodyMerged', {
                    target: `${testPrompt.providerName} / ${testPrompt.keyName}`,
                    total: testPrompt.modelsTotal,
                    added: testPrompt.modelsAdded,
                  })
                : t('testPrompt.bodyImported', {
                    target: `${testPrompt.providerName} / ${testPrompt.keyName}`,
                    total: testPrompt.modelsTotal,
                  })}
            </p>
            <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>
              {t('testPrompt.note')}
            </p>
            <div className="modal-footer">
              <button type="button" className="btn" onClick={() => setTestPrompt(null)}>{t('common.later')}</button>
              <button
                type="button"
                className="btn primary"
                onClick={() => {
                  const { providerId, keyId } = testPrompt
                  setTestPrompt(null)
                  onSelectKeyAndTest(providerId, keyId)
                }}
              >
                {t('common.testAll')}
              </button>
            </div>
          </div>
        </div>
      )}
      {adding && (
        <div className="modal-backdrop" onClick={() => setAdding(false)}>
          <form className="modal" onSubmit={handleAdd} onClick={(e) => e.stopPropagation()}>
            <h2>{t('providers.addTitle')}</h2>
            <div className="field-group">
              <div className="field-label"><span>{t('providers.domainOrUrl')}</span></div>
              <input {...NO_AUTO_CAP} className="input" placeholder="e.g. ai.example.com" value={url} onChange={(e) => setUrl(e.target.value)} required autoFocus />
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('providers.nameOptional')}</span></div>
              <input {...NO_AUTO_CAP} className="input" placeholder={t('common.optional')} value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <div className="modal-footer">
              <button type="button" className="btn" onClick={() => setAdding(false)}>{t('common.cancel')}</button>
              <button type="submit" className="btn primary" disabled={saving}>{saving ? t('common.checking') : t('common.add')}</button>
            </div>
          </form>
        </div>
      )}
      {providers.length === 0 ? (
        <div className="empty-guide-card">
          <div className="empty-guide-title">{t('providers.emptyGuideTitle')}</div>
          <p className="empty-guide-desc">{t('providers.emptyGuideDesc')}</p>
          <div className="row-actions" style={{ marginTop: 12 }}>
            <button className="btn primary" onClick={onOpenPairModal}>
              {extStatus && extStatus.paired_count > 0 && <span className="ext-dot on-primary" />}
              {t('ext.pairBtn')}
            </button>
            <button className="btn" onClick={() => setAdding(true)}>{t('common.addPlus')}</button>
          </div>
        </div>
      ) : (
        <div className="row-list">
          {enabledProviders.length === 0 && <div className="row"><span className="row-sub">{t('providers.noEnabled')}</span></div>}
          {enabledProviders.map((p, idx) => {
          const enabled = p.keys.reduce((acc, k) => acc + k.models.filter((m) => m.enabled).length, 0)
          return (
            <div
              key={p.id}
              className={`row clickable ${overIdx === idx ? 'drag-over' : ''}`}
              draggable
              onDragStart={() => setDragIdx(idx)}
              onDragOver={(e) => { e.preventDefault(); setOverIdx(idx) }}
              onDragLeave={() => setOverIdx(null)}
              onDrop={() => handleDrop(idx)}
              onContextMenu={(e) => {
                e.preventDefault()
                onOpenCtxMenu({ x: e.clientX, y: e.clientY, items: buildProvMenu(p) })
              }}
              onClick={() => onSelect(p.id)}
            >
              <div className="row-left">
                <span className="drag-handle" data-tip={t('common.dragToReorder')} onClick={(e) => e.stopPropagation()}>⋮⋮</span>
                <ProviderIconBadge provider={p} size={28} />
                <div className="row-main">
                  <div className="row-title">
                    <span>{p.name}</span>
                    {p.is_new && <span className="badge new">New</span>}
                  </div>
                  <div className="row-sub">
                    <a
                      className="ext-link"
                      href={p.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {displayURL(p.url)}
                    </a>
                    {' '}· {t('providers.keysCount', { keys: p.keys.length, models: enabled })}
                  </div>
                </div>
              </div>
              <div className="row-actions" onClick={(e) => e.stopPropagation()}>
                <button
                  className="btn ellipsis"
                  aria-label={t('common.moreActions')}
                  onClick={(e) => {
                    e.stopPropagation()
                    const pos = menuPosFromButton(e.currentTarget)
                    onOpenCtxMenu({ ...pos, items: buildProvMenu(p) })
                  }}
                >
                  ⋯
                </button>
              </div>
            </div>
          )
        })}
      </div>
      )}

      {disabledProviders.length > 0 && (
        <div className="section">
          <button className="btn ghost" onClick={() => setShowDisabled(!showDisabled)}>
            {showDisabled ? '▾' : '▸'} {t('providers.disabledSection', { count: disabledProviders.length })}
          </button>
          {showDisabled && (
            <div className="row-list" style={{ marginTop: 8 }}>
              {disabledProviders.map((p) => (
                <div
                  key={p.id}
                  className="row clickable"
                  onContextMenu={(e) => {
                    e.preventDefault()
                    onOpenCtxMenu({ x: e.clientX, y: e.clientY, items: buildProvMenu(p) })
                  }}
                  onClick={() => onSelect(p.id)}
                >
                  <div className="row-left">
                    <ProviderIconBadge provider={p} size={26} />
                    <div className="row-main">
                      <div className="row-title">{p.name}</div>
                      <div className="row-sub">
                        <a
                          className="ext-link"
                          href={p.url}
                          target="_blank"
                          rel="noopener noreferrer"
                          onClick={(e) => e.stopPropagation()}
                        >
                          {displayURL(p.url)}
                        </a>
                      </div>
                    </div>
                  </div>
                  <div className="row-actions" onClick={(e) => e.stopPropagation()}>
                    <button className="btn" onClick={() => toggleProviderDisabled(p)}>{t('common.enable')}</button>
                    <button
                      className="btn ellipsis"
                      aria-label={t('common.moreActions')}
                      onClick={(e) => {
                        e.stopPropagation()
                        const pos = menuPosFromButton(e.currentTarget)
                        onOpenCtxMenu({ ...pos, items: buildProvMenu(p) })
                      }}
                    >
                      ⋯
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

function ProviderDetailPage({
  provider,
  allowKeys,
  onBack,
  onSelectKey,
  onSelectKeyAndTest,
  onOpenCtxMenu,
  onOpenRename,
  onEditIcon,
  onRefresh,
  onNotify,
  onError,
}: {
  provider: ProviderItem | null
  allowKeys: boolean
  onBack: () => void
  onSelectKey: (id: string) => void
  onSelectKeyAndTest: (id: string) => void
  onOpenCtxMenu: (m: CtxMenuState) => void
  onOpenRename: (m: RenameModalState) => void
  onEditIcon: (p: ProviderItem) => void
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const [group, setGroup] = useState('')
  const [secret, setSecret] = useState('')
  const [saving, setSaving] = useState(false)
  const [testPromptKey, setTestPromptKey] = useState<{ id: string; name: string; modelCount: number } | null>(null)
  const [showDisabledKeys, setShowDisabledKeys] = useState(false)
  const [syncing, setSyncing] = useState(false)
  const [syncErrors, setSyncErrors] = useState<string[]>([])
  const [dragIdx, setDragIdx] = useState<number | null>(null)
  const [overIdx, setOverIdx] = useState<number | null>(null)

  const provId = provider?.id
  const keyCount = provider?.keys.length ?? 0

  // Auto-sync models when opening a provider page.
  useEffect(() => {
    if (!provId || keyCount === 0) return
    let cancelled = false
    setSyncing(true)
    setSyncErrors([])
    api.syncProvider(provId)
      .then((res) => {
        if (cancelled) return
        const errs = (res.results || [])
          .filter((r) => r.error)
          .map((r) => `${r.key_name}: ${r.error}`)
        setSyncErrors(errs)
        onRefresh()
      })
      .catch((err) => {
        if (!cancelled) setSyncErrors([err instanceof Error ? err.message : String(err)])
      })
      .finally(() => {
        if (!cancelled) setSyncing(false)
      })
    return () => { cancelled = true }
  }, [provId])

  if (!provider) return null

  const enabledKeys = provider.keys.filter((k) => !k.disabled)
  const disabledKeys = provider.keys.filter((k) => k.disabled)

  const toggleKeyDisabled = async (k: ProviderItem['keys'][number]) => {
    try {
      await api.updateKey(k.id, { disabled: !k.disabled })
      onRefresh()
    } catch (err) { onError(err) }
  }

  const buildKeyMenu = (k: ProviderItem['keys'][number]): CtxMenuState['items'] => [
    {
      label: t('provider.editNameGroup'),
      onClick: () =>
        onOpenRename({
          title: t('provider.editKeyTitle'),
          name: k.name,
          withGroup: true,
          group: k.group || '',
          onSubmit: async (nextName, nextGroup) => {
            await api.updateKey(k.id, { name: nextName, group: nextGroup ?? '' })
            onRefresh()
          },
        }),
    },
    {
      label: k.disabled ? t('provider.enableKey') : t('provider.disableKey'),
      onClick: () => toggleKeyDisabled(k),
    },
    {
      label: t('key.deleteKey'),
      onClick: async () => {
        try {
          await api.deleteKey(provider.id, k.id)
          onRefresh()
        } catch (err) { onError(err) }
      },
    },
  ]

  const handleAddKey = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const res = await api.addKey(provider.id, name.trim(), group.trim(), secret.trim())
      setAdding(false)
      setName('')
      setGroup('')
      setSecret('')
      if (res.sync_error) {
        onNotify(`Added key (model sync failed: ${res.sync_error})`)
      } else {
        if (res.key.models.length > 0) {
          setTestPromptKey({ id: res.key.id, name: res.key.name, modelCount: res.key.models.length })
        }
      }
      onRefresh()
    } catch (err) {
      onError(err)
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async () => {
    try {
      await api.deleteProvider(provider.id)
      onBack()
      onRefresh()
    } catch (err) { onError(err) }
  }

  const handleDrop = async (targetIdx: number) => {
    if (dragIdx === null || dragIdx === targetIdx) {
      setDragIdx(null)
      setOverIdx(null)
      return
    }
    const nextEnabled = reorderList(enabledKeys, dragIdx, targetIdx)
    const ids = [...nextEnabled.map((k) => k.id), ...disabledKeys.map((k) => k.id)]
    setDragIdx(null)
    setOverIdx(null)
    try {
      await api.reorderKeys(provider.id, ids)
      onRefresh()
    } catch (e) { onError(e) }
  }

  return (
    <div>
      <BreadcrumbNav
        items={[
          { label: t('nav.providers'), onClick: onBack },
          { label: provider.name },
        ]}
      />
      <div className="header">
        <div className="breadcrumb">
          <button
            type="button"
            className="provider-icon-btn"
            data-tip="Edit icon"
            onClick={() => onEditIcon(provider)}
          >
            <ProviderIconBadge provider={provider} size={28} />
          </button>
          <InlineEditable
            value={provider.name}
            onSave={async (nextName) => {
              try {
                await api.updateProvider(provider.id, { name: nextName })
                onRefresh()
              } catch (e) { onError(e) }
            }}
          />
          {syncing && <span className="badge">{t('common.syncing')}</span>}
        </div>
        <div className="row-actions">
          <button className="btn primary" onClick={() => setAdding(!adding)}>{t('provider.addKey')}</button>
        </div>
      </div>
      <div className="row-sub" style={{ marginBottom: 16 }}>
        <a className="ext-link" href={provider.url} target="_blank" rel="noopener noreferrer">
          {displayURL(provider.url)}
        </a>
      </div>

      {syncErrors.length > 0 && (() => {
        const fe = formatFriendlyError(syncErrors[0])
        return (
          <div className="banner" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
            <div>
              <strong>⚠ {fe.summary}</strong>
              <div className="row-sub" style={{ whiteSpace: 'normal' }}>{fe.action}</div>
            </div>
            <button
              type="button"
              className="btn"
              style={{ flexShrink: 0 }}
              onClick={() => copyText(syncErrors.join('\n'), () => onNotify('Copied error details'))}
            >
              Copy error
            </button>
          </div>
        )
      })()}

      {adding && (
        <div className="modal-backdrop" onClick={() => setAdding(false)}>
          <form className="modal" onSubmit={handleAddKey} onClick={(e) => e.stopPropagation()}>
            <h2>{t('provider.addKeyTitle')}</h2>
            <div className="field-group">
              <div className="field-label"><span>{t('provider.keyName')}</span></div>
              <input {...NO_AUTO_CAP} className="input" placeholder="e.g. claude" value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('provider.groupOptional')}</span></div>
              <input {...NO_AUTO_CAP} className="input" placeholder="e.g. claude" value={group} onChange={(e) => setGroup(e.target.value)} />
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('provider.apiKey')}</span></div>
              <input {...NO_AUTO_CAP} className="input mono" type="password" placeholder="sk-..." value={secret} onChange={(e) => setSecret(e.target.value)} required />
            </div>
            <div className="modal-footer">
              <button type="button" className="btn" onClick={() => setAdding(false)}>{t('common.cancel')}</button>
              <button type="submit" className="btn primary" disabled={saving}>{saving ? t('common.saving') : t('common.save')}</button>
            </div>
          </form>
        </div>
      )}

      <div className="row-list">
        {enabledKeys.length === 0 && <div className="row"><span className="row-sub">{t('provider.noKeys')}</span></div>}
        {enabledKeys.map((k, idx) => {
          const enabled = k.models.filter((m) => m.enabled).length
          return (
            <div
              key={k.id}
              className={`row clickable ${overIdx === idx ? 'drag-over' : ''}`}
              draggable
              onDragStart={() => setDragIdx(idx)}
              onDragOver={(e) => { e.preventDefault(); setOverIdx(idx) }}
              onDragLeave={() => setOverIdx(null)}
              onDrop={() => handleDrop(idx)}
              onContextMenu={(e) => {
                e.preventDefault()
                onOpenCtxMenu({ x: e.clientX, y: e.clientY, items: buildKeyMenu(k) })
              }}
              onClick={() => onSelectKey(k.id)}
            >
              <div className="row-left">
                <span className="drag-handle" data-tip={t('common.dragToReorder')} onClick={(e) => e.stopPropagation()}>⋮⋮</span>
                <div className="row-main">
                  <div className="row-title">
                    <span>{k.name}</span>
                    {k.group && <span className="badge">{k.group}</span>}
                  </div>
                  <div className="row-sub mono">sk-****{k.last4} · {t('provider.keyModelsEnabled', { enabled, total: k.models.length })}</div>
                </div>
              </div>
              <div className="row-actions" onClick={(e) => e.stopPropagation()}>
                <button
                  className="btn ellipsis"
                  aria-label={t('common.moreActions')}
                  onClick={(e) => {
                    e.stopPropagation()
                    const pos = menuPosFromButton(e.currentTarget)
                    onOpenCtxMenu({ ...pos, items: buildKeyMenu(k) })
                  }}
                >
                  ⋯
                </button>
              </div>
            </div>
          )
        })}
      </div>

      {disabledKeys.length > 0 && (
        <div className="section">
          <button className="btn ghost" onClick={() => setShowDisabledKeys(!showDisabledKeys)}>
            {showDisabledKeys ? '▾' : '▸'} {t('providers.disabledSection', { count: disabledKeys.length })}
          </button>
          {showDisabledKeys && (
            <div className="row-list" style={{ marginTop: 8 }}>
              {disabledKeys.map((k) => (
                <div
                  key={k.id}
                  className="row clickable"
                  onContextMenu={(e) => {
                    e.preventDefault()
                    onOpenCtxMenu({ x: e.clientX, y: e.clientY, items: buildKeyMenu(k) })
                  }}
                  onClick={() => onSelectKey(k.id)}
                >
                  <div className="row-main">
                    <div className="row-title">
                      <span>{k.name}</span>
                      {k.group && <span className="badge">{k.group}</span>}
                    </div>
                    <div className="row-sub mono">sk-****{k.last4}</div>
                  </div>
                  <div className="row-actions" onClick={(e) => e.stopPropagation()}>
                    <button className="btn" onClick={() => toggleKeyDisabled(k)}>{t('common.enable')}</button>
                    <button
                      className="btn ellipsis"
                      aria-label={t('common.moreActions')}
                      onClick={(e) => {
                        e.stopPropagation()
                        const pos = menuPosFromButton(e.currentTarget)
                        onOpenCtxMenu({ ...pos, items: buildKeyMenu(k) })
                      }}
                    >
                      ⋯
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      <div className="section">
        <button className="btn danger" onClick={handleDelete}>{t('providers.deleteProvider')}</button>
      </div>

      {testPromptKey && (
        <div className="modal-backdrop" onClick={() => setTestPromptKey(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{t('testPrompt.title')}</h2>
            <p style={{ margin: 0 }}>
              {t('testPrompt.bodySynced', { target: testPromptKey.name, total: testPromptKey.modelCount })}
            </p>
            <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>
              {t('testPrompt.note')}
            </p>
            <div className="modal-footer">
              <button type="button" className="btn" onClick={() => setTestPromptKey(null)}>{t('common.later')}</button>
              <button
                type="button"
                className="btn primary"
                onClick={() => {
                  const id = testPromptKey.id
                  setTestPromptKey(null)
                  onSelectKeyAndTest(id)
                }}
              >
                {t('common.testAll')}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

function KeyDetailPage({
  provider,
  keyId,
  autoTest,
  onAutoTestStarted,
  allowKeys,
  onBack,
  onBackToProviders,
  onEditModel,
  onOpenCtxMenu,
  buildModelMetaMenuItems,
  onRefresh,
  onNotify,
  onError,
}: {
  provider: ProviderItem | null
  keyId: string
  autoTest?: boolean
  onAutoTestStarted?: () => void
  allowKeys: boolean
  onBack: () => void
  onBackToProviders: () => void
  onEditModel: (m: EditingModelState) => void
  onOpenCtxMenu: (m: CtxMenuState) => void
  buildModelMetaMenuItems: (keyId: string, model: ModelItem) => CtxMenuState['items']
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [search, setSearch] = useState('')
  const [secret, setSecret] = useState<string | null>(null)
  const [syncing, setSyncing] = useState(false)
  const [syncError, setSyncError] = useState<string | null>(null)
  const [testingModelId, setTestingModelId] = useState<string | null>(null)
  const [testAllResults, setTestAllResults] = useState<
    { modelId: string; status: 'pending' | 'testing' | 'ok' | 'fail'; statusCode?: number; latencyMs?: number; error?: string }[] | null
  >(null)
  const [testingAll, setTestingAll] = useState(false)
  const [disablingFailed, setDisablingFailed] = useState(false)
  const key = provider?.keys.find((k) => k.id === keyId)

  // Auto-sync models when opening a key page (skip if arriving directly from Add Key -> Test All).
  useEffect(() => {
    if (!keyId) return
    let cancelled = false
    setSecret(null)
    if (autoTest && key && key.models.length > 0) {
      onAutoTestStarted?.()
      void runTestAll(key.models)
      return
    }
    setSyncing(true)
    setSyncError(null)
    api.syncKey(keyId)
      .then(() => {
        if (!cancelled) onRefresh()
      })
      .catch((err) => {
        if (!cancelled) setSyncError(err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        if (!cancelled) setSyncing(false)
      })
    return () => { cancelled = true }
  }, [keyId, autoTest])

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
      onRefresh()
    } catch (e) { onError(e) }
  }

  const toggleReveal = async () => {
    if (secret) {
      setSecret(null)
      return
    }
    try {
      const r = await api.getKeySecret(key.id)
      setSecret(r.secret)
    } catch (e) { onError(e) }
  }

  const testSingleModel = async (m: ModelItem) => {
    setTestingModelId(m.id)
    try {
      const res = await api.testModel(key.id, m.id)
      if (res.ok) {
        onNotify(`${m.id}: Available (${res.latency_ms}ms)`)
      } else {
        const fe = formatFriendlyError(res.error || `HTTP ${res.status_code}`)
        onNotify(`${m.id}: ${fe.summary}`)
      }
    } catch (e) {
      onError(e)
    } finally {
      setTestingModelId(null)
    }
  }

  const runTestAll = async (overrideTargets?: ModelItem[]) => {
    const targets = overrideTargets || filtered
    if (targets.length === 0) return
    setTestingAll(true)
    setTestAllResults(targets.map((m) => ({ modelId: m.id, status: 'pending' })))

    // Run up to 4 probes concurrently and update rows live.
    const concurrency = 4
    let nextIdx = 0
    const worker = async () => {
      while (nextIdx < targets.length) {
        const idx = nextIdx++
        const m = targets[idx]
        setTestAllResults((prev) =>
          prev ? prev.map((r, i) => (i === idx ? { ...r, status: 'testing' } : r)) : prev,
        )
        try {
          const res = await api.testModel(key.id, m.id)
          setTestAllResults((prev) =>
            prev
              ? prev.map((r, i) =>
                  i === idx
                    ? {
                        ...r,
                        status: res.ok ? 'ok' : 'fail',
                        statusCode: res.status_code,
                        latencyMs: res.latency_ms,
                        error: res.error,
                      }
                    : r,
                )
              : prev,
          )
        } catch (err) {
          setTestAllResults((prev) =>
            prev
              ? prev.map((r, i) =>
                  i === idx
                    ? { ...r, status: 'fail', error: err instanceof Error ? err.message : String(err) }
                    : r,
                )
              : prev,
          )
        }
      }
    }
    await Promise.all(Array.from({ length: Math.min(concurrency, targets.length) }, () => worker()))
    setTestingAll(false)
  }

  const failedEnabledIds = (testAllResults || [])
    .filter((r) => r.status === 'fail')
    .map((r) => r.modelId)
    .filter((id) => key.models.some((m) => m.id === id && m.enabled))

  const disableUnavailable = async () => {
    if (failedEnabledIds.length === 0) return
    setDisablingFailed(true)
    try {
      await api.updateKeyModels(key.id, { disable: failedEnabledIds })
      onNotify(`Disabled ${failedEnabledIds.length} unavailable ${failedEnabledIds.length === 1 ? 'model' : 'models'}`)
      onRefresh()
    } catch (e) {
      onError(e)
    } finally {
      setDisablingFailed(false)
    }
  }

  return (
    <div>
      <BreadcrumbNav
        items={[
          { label: t('nav.providers'), onClick: onBackToProviders },
          { label: provider.name, onClick: onBack },
          { label: key.name },
        ]}
      />
      <div className="header">
        <div className="breadcrumb">
          <InlineEditable
            value={key.name}
            onSave={async (nextName) => {
              try {
                await api.updateKey(key.id, { name: nextName })
                onRefresh()
              } catch (e) { onError(e) }
            }}
          />
          <InlineEditable
            variant="badge"
            value={key.group || ''}
            placeholder="+ group"
            onSave={async (nextGroup) => {
              try {
                await api.updateKey(key.id, { group: nextGroup })
                onRefresh()
              } catch (e) { onError(e) }
            }}
          />
          {syncing && <span className="badge">{t('common.syncing')}</span>}
        </div>
      </div>

      {syncError && (() => {
        const fe = formatFriendlyError(syncError)
        return (
          <div className="banner" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
            <div>
              <strong>⚠ {fe.summary}</strong>
              <div className="row-sub" style={{ whiteSpace: 'normal' }}>{fe.action}</div>
            </div>
            <button
              type="button"
              className="btn"
              style={{ flexShrink: 0 }}
              onClick={() => copyText(fe.detail, () => onNotify('Copied error details'))}
            >
              Copy error
            </button>
          </div>
        )
      })()}

      <div className="form-row" style={{ marginBottom: 20 }}>
        <span
          className="mono inline-editable"
          data-tip={secret ? t('common.clickToHide') : t('common.clickToReveal')}
          onClick={toggleReveal}
        >
          {secret || `sk-************${key.last4}`}
        </span>
      </div>

      <div className="header" style={{ marginBottom: 10 }}>
        <div className="form-row">
          <button className="btn" onClick={() => bulk(true)}>{t('key.selectAll')}</button>
          <button className="btn" onClick={() => bulk(false)}>{t('key.selectNone')}</button>
        </div>
        <div className="row-actions">
          <button className="btn" onClick={() => runTestAll()} disabled={testingAll || filtered.length === 0}>
            {testingAll ? t('common.testing') : t('common.testAll')}
          </button>
          <input {...NO_AUTO_CAP} className="input" placeholder={t('key.searchModels')} value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>
      </div>

      <div className="row-list">
        {filtered.map((m) => {
          const buildRowMenu = (): CtxMenuState['items'] => [
            {
              label: t('common.test'),
              onClick: () => testSingleModel(m),
            },
            {
              label: t('agent.editModelMeta'),
              onClick: () => onEditModel({ keyId: key.id, providerName: provider.name, keyName: key.name, model: m }),
            },
            ...buildModelMetaMenuItems(key.id, m),
          ]
          return (
            <div
              key={m.id}
              className="row"
              onContextMenu={(e) => {
                e.preventDefault()
                onOpenCtxMenu({ x: e.clientX, y: e.clientY, items: buildRowMenu() })
              }}
            >
              <div className="row-left">
                <input type="checkbox" checked={m.enabled} onChange={() => toggle(m.id, !m.enabled)} />
                <button
                  className="link-btn mono"
                  onClick={() => onEditModel({ keyId: key.id, providerName: provider.name, keyName: key.name, model: m })}
                >
                  {m.id}
                </button>
                {testingModelId === m.id && <span className="badge">{t('common.testing')}</span>}
              </div>
              <div className="row-actions">
                <button
                  className="btn ellipsis"
                  aria-label={t('common.moreActions')}
                  onClick={(e) => {
                    e.stopPropagation()
                    const pos = menuPosFromButton(e.currentTarget)
                    onOpenCtxMenu({ ...pos, items: buildRowMenu() })
                  }}
                >
                  ⋯
                </button>
              </div>
            </div>
          )
        })}
      </div>

      {testAllResults && (
        <div className="modal-backdrop" onClick={() => !testingAll && setTestAllResults(null)}>
          <div className="modal" style={{ maxWidth: 620, maxHeight: '80vh', display: 'flex', flexDirection: 'column' }} onClick={(e) => e.stopPropagation()}>
            <h2>{testingAll ? t('key.testingModels') : t('key.testResultsTitle')}</h2>
            <div style={{ overflowY: 'auto', flex: 1 }}>
              <table className="table">
                <thead>
                  <tr>
                    <th>{t('activity.colModel')}</th>
                    <th>{t('activity.colStatus')}</th>
                    <th>{t('activity.colLatency')}</th>
                  </tr>
                </thead>
                <tbody>
                  {testAllResults.map((r) => (
                    <tr key={r.modelId}>
                      <td className="mono">{r.modelId}</td>
                      <td title={r.error || undefined}>
                        {r.status === 'pending' && <span className="row-sub">{t('key.pending')}</span>}
                        {r.status === 'testing' && <span className="row-sub">{t('common.testing')}</span>}
                        {r.status === 'ok' && <span style={{ color: 'var(--ok)' }}>{t('key.available')}</span>}
                        {r.status === 'fail' && (
                          <span style={{ color: 'var(--danger)' }}>
                            {t('key.unavailable')}{r.statusCode ? ` (${r.statusCode})` : ''}
                          </span>
                        )}
                      </td>
                      <td className="mono">{r.latencyMs !== undefined ? `${r.latencyMs}ms` : '-'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="modal-footer">
              {!testingAll && failedEnabledIds.length > 0 && (
                <button
                  type="button"
                  className="btn danger"
                  disabled={disablingFailed}
                  onClick={disableUnavailable}
                >
                  {disablingFailed ? t('key.disabling') : t('key.disableUnavailable', { count: failedEnabledIds.length })}
                </button>
              )}
              <div style={{ flex: 1 }} />
              <button type="button" className="btn primary" disabled={testingAll} onClick={() => setTestAllResults(null)}>
                Done
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

function ModelMetaModal({
  state,
  onClose,
  onSaved,
  onError,
}: {
  state: EditingModelState
  onClose: () => void
  onSaved: () => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const { model, keyId, providerName, keyName } = state
  const [contextWindow, setContextWindow] = useState(String(model.context_window || ''))
  const [maxTokens, setMaxTokens] = useState(String(model.max_tokens || ''))
  const [reasoning, setReasoning] = useState(Boolean(model.reasoning))
  const [inputText, setInputText] = useState((model.input || ['text']).join(', '))
  const [protocols, setProtocols] = useState<string[]>(model.protocols || [])
  const [saving, setSaving] = useState(false)

  const overrides = model.user_overrides || {}
  const hasAnyOverride = Object.keys(overrides).length > 0

  const toggleProto = (p: string) => {
    setProtocols((prev) => (prev.includes(p) ? prev.filter((x) => x !== p) : [...prev, p]))
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    if (protocols.length === 0) return
    setSaving(true)
    try {
      const ctxVal = Number(contextWindow)
      const maxVal = Number(maxTokens)
      const inputs = inputText.split(',').map((s) => s.trim()).filter(Boolean)
      await api.updateModelMeta(keyId, {
        model_id: model.id,
        context_window: ctxVal > 0 ? ctxVal : undefined,
        max_tokens: maxVal > 0 ? maxVal : undefined,
        reasoning,
        input: inputs.length > 0 ? inputs : ['text'],
        protocols,
      })
      onSaved()
    } catch (err) {
      onError(err)
    } finally {
      setSaving(false)
    }
  }

  const handleReset = async () => {
    setSaving(true)
    try {
      await api.updateModelMeta(keyId, {
        model_id: model.id,
        reset_fields: ['protocols', 'context_window', 'max_tokens', 'reasoning', 'input'],
      })
      onSaved()
    } catch (err) {
      onError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal" onSubmit={handleSave} onClick={(e) => e.stopPropagation()}>
        <div>
          <h2 className="mono">{model.id}</h2>
          <div className="row-sub">{providerName} / {keyName}</div>
        </div>

        <div className="field-group">
          <div className="field-label">
            <span>{t('modelMeta.contextWindow')}</span>
            <span className="badge">{overrides.context_window ? t('common.custom') : 'models.dev'}</span>
          </div>
          <input className="input mono" type="number" min={1} value={contextWindow} onChange={(e) => setContextWindow(e.target.value)} />
        </div>

        <div className="field-group">
          <div className="field-label">
            <span>{t('modelMeta.maxTokens')}</span>
            <span className="badge">{overrides.max_tokens ? t('common.custom') : 'models.dev'}</span>
          </div>
          <input className="input mono" type="number" min={1} value={maxTokens} onChange={(e) => setMaxTokens(e.target.value)} />
        </div>

        <div className="field-group">
          <div className="field-label">
            <span>{t('modelMeta.inputModalities')}</span>
            <span className="badge">{overrides.input ? t('common.custom') : 'models.dev'}</span>
          </div>
          <input {...NO_AUTO_CAP} className="input mono" value={inputText} onChange={(e) => setInputText(e.target.value)} />
        </div>

        <div className="field-group">
          <div className="field-label">
            <span>{t('modelMeta.protocols')}</span>
            <span className="badge">{overrides.protocols ? t('common.custom') : 'models.dev'}</span>
          </div>
          <div className="form-row">
            {ALL_PROTOCOLS.map((p) => (
              <label key={p} style={{ display: 'flex', alignItems: 'center', gap: 5, fontSize: 13 }}>
                <input type="checkbox" checked={protocols.includes(p)} onChange={() => toggleProto(p)} />
                {p}
              </label>
            ))}
          </div>
        </div>

        <div className="field-label">
          <label style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13, color: 'var(--text)' }}>
            <input type="checkbox" checked={reasoning} onChange={(e) => setReasoning(e.target.checked)} />
            {t('modelMeta.supportsReasoning')}
          </label>
          <span className="badge">{overrides.reasoning ? t('common.custom') : 'models.dev'}</span>
        </div>

        <div className="modal-footer">
          {hasAnyOverride && (
            <button type="button" className="btn" onClick={handleReset} disabled={saving}>
              {t('modelMeta.resetToCatalog')}
            </button>
          )}
          <div style={{ flex: 1 }} />
          <button type="button" className="btn" onClick={onClose}>{t('common.cancel')}</button>
          <button type="submit" className="btn primary" disabled={saving || protocols.length === 0}>
            {saving ? t('common.saving') : t('common.save')}
          </button>
        </div>
      </form>
    </div>
  )
}

function RenameModal({
  state,
  onClose,
  onError,
}: {
  state: RenameModalState
  onClose: () => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [name, setName] = useState(state.name)
  const [group, setGroup] = useState(state.group || '')
  const [saving, setSaving] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name.trim()) return
    setSaving(true)
    try {
      await state.onSubmit(name.trim(), state.withGroup ? group.trim() : undefined)
      onClose()
    } catch (err) {
      onError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal" onSubmit={submit} onClick={(e) => e.stopPropagation()}>
        <h2>{state.title}</h2>
        <div className="field-group">
          <div className="field-label"><span>{t('agents.name')}</span></div>
          <input {...NO_AUTO_CAP} className="input" value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
        </div>
        {state.withGroup && (
          <div className="field-group">
            <div className="field-label"><span>{t('provider.groupOptional')}</span></div>
            <input {...NO_AUTO_CAP} className="input" value={group} placeholder="e.g. claude" onChange={(e) => setGroup(e.target.value)} />
          </div>
        )}
        <div className="modal-footer">
          <button type="button" className="btn" onClick={onClose}>{t('common.cancel')}</button>
          <button type="submit" className="btn primary" disabled={saving || !name.trim()}>
            {saving ? t('common.saving') : t('common.save')}
          </button>
        </div>
      </form>
    </div>
  )
}

function ProviderIconModal({
  provider,
  onClose,
  onSaved,
  onError,
}: {
  provider: ProviderItem
  onClose: () => void
  onSaved: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [text, setText] = useState(provider.icon?.text || provider.name[0]?.toUpperCase() || 'P')
  const [color, setColor] = useState(provider.icon?.color || ICON_COLORS[1])
  const [dataURL, setDataURL] = useState(provider.icon?.data_url || '')
  const [mode, setMode] = useState<'image' | 'badge'>(provider.icon?.data_url ? 'image' : 'badge')
  const [saving, setSaving] = useState(false)

  const previewIcon: ProviderIcon = mode === 'image' && dataURL ? { data_url: dataURL } : { text: text.trim().slice(0, 2), color }

  const onFileChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    if (!file) return
    if (file.size > 384 * 1024) {
      onError(new Error('Image is too large (max 384KB)'))
      return
    }
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string') {
        setDataURL(reader.result)
        setMode('image')
      }
    }
    reader.readAsDataURL(file)
  }

  const handleFetchFavicon = async () => {
    setSaving(true)
    try {
      await api.updateProvider(provider.id, { fetch_favicon: true })
      onSaved(`Fetched favicon for ${provider.name}`)
    } catch (err) {
      onError(err)
    } finally {
      setSaving(false)
    }
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      await api.updateProvider(provider.id, { icon: previewIcon })
      onSaved(`Updated icon for ${provider.name}`)
    } catch (err) {
      onError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal" onSubmit={handleSave} onClick={(e) => e.stopPropagation()}>
        <div className="form-row" style={{ justifyContent: 'space-between' }}>
          <h2>{t('iconModal.title', { name: provider.name })}</h2>
          <ProviderIconBadge provider={{ name: provider.name, icon: previewIcon }} size={36} />
        </div>

        <div className="field-group">
          <div className="field-label"><span>{t('iconModal.letterColor')}</span></div>
          <div className="form-row">
            <input
              {...NO_AUTO_CAP}
              className="input"
              style={{ width: 64, textAlign: 'center' }}
              maxLength={2}
              value={text}
              onChange={(e) => {
                setText(e.target.value)
                setMode('badge')
              }}
            />
            <div className="color-swatches">
              {ICON_COLORS.map((c) => (
                <button
                  key={c}
                  type="button"
                  className={`color-swatch ${mode === 'badge' && color === c ? 'selected' : ''}`}
                  style={{ background: c }}
                  onClick={() => {
                    setColor(c)
                    setMode('badge')
                  }}
                />
              ))}
              <input
                type="color"
                value={color}
                title="Custom color"
                onChange={(e) => {
                  setColor(e.target.value)
                  setMode('badge')
                }}
              />
            </div>
          </div>
        </div>

        <div className="field-group">
          <div className="field-label"><span>{t('iconModal.uploadImage')}</span></div>
          <input type="file" accept="image/*" onChange={onFileChange} />
        </div>

        <div className="modal-footer">
          <button type="button" className="btn" disabled={saving} onClick={handleFetchFavicon}>
            {t('iconModal.fetchFavicon')}
          </button>
          <div style={{ flex: 1 }} />
          <button type="button" className="btn" onClick={onClose}>{t('common.cancel')}</button>
          <button type="submit" className="btn primary" disabled={saving}>
            {saving ? t('common.saving') : t('common.save')}
          </button>
        </div>
      </form>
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
  const { t } = useI18n()
  const [agentFilter, setAgentFilter] = useState('')
  const [errorsOnly, setErrorsOnly] = useState(false)

  // Auto-refresh activity every 3s (supplements live SSE when gateway runs in a separate process).
  useEffect(() => {
    const timer = window.setInterval(onRefresh, 3000)
    return () => window.clearInterval(timer)
  }, [onRefresh])

  const filtered = entries.filter((e) => {
    if (agentFilter && e.agent_id !== agentFilter) return false
    if (errorsOnly && e.status_code > 0 && e.status_code < 400) return false
    return true
  })

  return (
    <div>
      <div className="header">
        <h1>{t('activity.title')}</h1>
        <div className="row-actions">
          <select className="input" value={agentFilter} onChange={(e) => setAgentFilter(e.target.value)}>
            <option value="">{t('nav.agents')}</option>
            {agents.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
          </select>
          <label style={{ display: 'flex', alignItems: 'center', gap: 5, fontSize: 13 }}>
            <input type="checkbox" checked={errorsOnly} onChange={(e) => setErrorsOnly(e.target.checked)} />
            {t('activity.errorsOnly')}
          </label>
        </div>
      </div>

      <table className="table">
        <thead>
          <tr>
            <th>{t('activity.colTime')}</th>
            <th>{t('activity.colAgent')}</th>
            <th>{t('activity.colModel')}</th>
            <th>{t('activity.colRoute')}</th>
            <th>{t('activity.colStatus')}</th>
            <th>{t('activity.colLatency')}</th>
            <th>{t('activity.colInput')}</th>
            <th>{t('activity.colOutput')}</th>
            <th>{t('activity.colCacheRead')}</th>
            <th>{t('activity.colCacheWrite')}</th>
            <th>{t('activity.colCacheHit')}</th>
          </tr>
        </thead>
        <tbody>
          {filtered.length === 0 && (
            <tr><td colSpan={11} className="row-sub">{t('activity.empty')}</td></tr>
          )}
          {filtered.map((e) => {
            const inTok = e.input_tokens || 0
            const outTok = e.output_tokens || 0
            const cRead = e.cache_read_tokens || 0
            const cWrite = e.cache_write_tokens || 0
            const denom = e.protocol === 'anthropic' ? inTok + cRead + cWrite : Math.max(inTok, cRead)
            const hitRate = denom > 0 && cRead > 0 ? `${Math.round((cRead / denom) * 100)}%` : '-'
            return (
              <tr key={e.id}>
                <td className="mono">{new Date(e.timestamp).toLocaleTimeString()}</td>
                <td>{e.agent_name}</td>
                <td className="mono">{e.model}</td>
                <td>{e.provider_name ? `${e.provider_name}/${e.key_name}` : '-'}</td>
                <td
                  style={{ color: e.status_code === 0 || e.status_code >= 400 ? 'var(--danger)' : 'var(--ok)' }}
                  title={e.error || undefined}
                >
                  {e.status_code || 'ERR'}
                </td>
                <td>{e.latency_ms}ms</td>
                <td className="mono">{inTok ? inTok.toLocaleString() : '-'}</td>
                <td className="mono">{outTok ? outTok.toLocaleString() : '-'}</td>
                <td className="mono">{cRead ? cRead.toLocaleString() : '-'}</td>
                <td className="mono">{cWrite ? cWrite.toLocaleString() : '-'}</td>
                <td className="mono">{hitRate}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function GatewayPage({ status }: { status: StatusResponse }) {
  const { t } = useI18n()
  const h = status.gateway.health
  return (
    <div>
      <div className="header"><h1>{t('gateway.title')}</h1></div>
      <div className="row-list">
        <div className="row">
          <span className="row-sub">{t('gateway.status')}</span>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
            <span className={`dot ${status.gateway.running ? 'ok' : 'err'}`} />
            <span>
              {status.gateway.running
                ? t('gateway.runningOn', { port: status.gateway.port, pid: h?.pid ?? '-' })
                : t('gateway.stopped')}
            </span>
          </span>
        </div>
        {h && (
          <div className="row">
            <span className="row-sub">{t('gateway.today')}</span>
            <span>{h.stats.today_requests} requests · {(h.stats.error_rate * 100).toFixed(1)}% errors · p50 {h.stats.p50_latency_ms}ms</span>
          </div>
        )}
        <div className="row">
          <span className="row-sub">{t('gateway.endpoints')}</span>
          <span className="mono">/v1/messages · /v1/responses · /v1/chat/completions · /v1/models</span>
        </div>
        <div className="row">
          <span className="row-sub">{t('gateway.internal')}</span>
          <span className="mono">/0key/api · /0key/catalog/&lt;agent&gt;</span>
        </div>
      </div>
    </div>
  )
}

function SettingsPage({
  status,
  extStatus,
  onOpenPairModal,
  appearance,
  onChangeAppearance,
  language,
  onChangeLanguage,
  onRefresh,
  onNotify,
  onError,
}: {
  status: StatusResponse
  extStatus: ExtensionStatus | null
  onOpenPairModal: () => void
  appearance: 'auto' | 'light' | 'dark'
  onChangeAppearance: (next: 'auto' | 'light' | 'dark') => void
  language: LanguagePref
  onChangeLanguage: (next: LanguagePref) => void
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [port, setPort] = useState(String(status.settings.gateway_port))
  const [proxyModalOpen, setProxyModalOpen] = useState(false)
  const [proxyUrl, setProxyUrl] = useState(status.settings.proxy_url || '')
  const [proxyUser, setProxyUser] = useState(status.settings.proxy_username || '')
  const [proxyPass, setProxyPass] = useState('')
  const [proxyPassTouched, setProxyPassTouched] = useState(false)
  const [proxyImportNote, setProxyImportNote] = useState('')
  const [proxySaving, setProxySaving] = useState(false)
  const [syncingCatalog, setSyncingCatalog] = useState(false)
  const [vaultModalOpen, setVaultModalOpen] = useState(false)
  const [vaultCurPw, setVaultCurPw] = useState('')
  const [vaultNewPw, setVaultNewPw] = useState('')
  const [vaultConfirmPw, setVaultConfirmPw] = useState('')
  const [vaultErr, setVaultErr] = useState('')
  const [vaultSaving, setVaultSaving] = useState(false)
  const [kdfTarget, setKdfTarget] = useState<'argon2id' | 'pbkdf2-sha256' | null>(null)
  const [kdfPw, setKdfPw] = useState('')
  const [kdfErr, setKdfErr] = useState('')
  const [kdfSaving, setKdfSaving] = useState(false)

  const submitChangeVaultPassword = async (e: React.FormEvent) => {
    e.preventDefault()
    setVaultErr('')
    if (vaultNewPw.length < 6) {
      setVaultErr(t('vault.errTooShort'))
      return
    }
    if (vaultNewPw !== vaultConfirmPw) {
      setVaultErr(t('vault.errMismatch'))
      return
    }
    setVaultSaving(true)
    try {
      await api.vaultChangePassword(vaultCurPw, vaultNewPw)
      setVaultModalOpen(false)
      setVaultCurPw('')
      setVaultNewPw('')
      setVaultConfirmPw('')
      onNotify(t('vault.changed'))
      onRefresh()
    } catch (err) {
      setVaultErr(err instanceof APIError ? err.message : String(err))
    } finally {
      setVaultSaving(false)
    }
  }

  const lockVaultNow = async () => {
    try {
      await api.vaultLock()
      onRefresh()
    } catch (err) {
      onError(err)
    }
  }

  const currentVaultKDF: 'argon2id' | 'pbkdf2-sha256' =
    status.vault?.kdf === 'pbkdf2-sha256' ? 'pbkdf2-sha256' : 'argon2id'

  const submitChangeKDF = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!kdfTarget) return
    setKdfErr('')
    if (!kdfPw) {
      setKdfErr(t('vault.kdfPasswordRequired'))
      return
    }
    setKdfSaving(true)
    try {
      await api.vaultChangeKDF(kdfPw, kdfTarget)
      setKdfTarget(null)
      setKdfPw('')
      onRefresh()
      onNotify(t('vault.kdfChanged', { kdf: kdfTarget === 'argon2id' ? 'Argon2id' : 'PBKDF2-SHA256' }))
    } catch (err) {
      setKdfErr(err instanceof APIError ? err.message : String(err))
    } finally {
      setKdfSaving(false)
    }
  }

  const openProxyModal = () => {
    setProxyUrl(status.settings.proxy_url || '')
    setProxyUser(status.settings.proxy_username || '')
    setProxyPass('')
    setProxyPassTouched(false)
    setProxyImportNote('')
    setProxyModalOpen(true)
  }

  const handleImportSystemProxy = async () => {
    setProxyImportNote('')
    try {
      const res = await api.detectSystemProxy()
      if (!res.detected || !res.url) {
        setProxyImportNote(t('settings.proxyImportNone'))
        return
      }
      setProxyUrl(res.url)
      if (res.username) setProxyUser(res.username)
      setProxyImportNote(t('settings.proxyImportSuccess', { source: res.source || 'System', url: res.url }))
    } catch (e) {
      onError(e)
    }
  }

  const saveProxyModal = async (e: React.FormEvent) => {
    e.preventDefault()
    setProxySaving(true)
    try {
      const trimmedUrl = proxyUrl.trim()
      const patch: Partial<StatusResponse['settings']> & { proxy_password?: string } = {
        proxy_url: trimmedUrl,
        proxy_username: proxyUser.trim(),
        proxy_enabled: trimmedUrl !== '',
      }
      if (proxyPassTouched) {
        patch.proxy_password = proxyPass
      }
      await api.updateSettings(patch)
      setProxyModalOpen(false)
      onRefresh()
    } catch (err) {
      onError(err)
    } finally {
      setProxySaving(false)
    }
  }

  const update = async (patch: Partial<StatusResponse['settings']>) => {
    try {
      await api.updateSettings(patch)
      onRefresh()
    } catch (e) { onError(e) }
  }

  const syncCatalog = async () => {
    setSyncingCatalog(true)
    try {
      const res = await api.syncCatalog()
      onNotify(`Synced models.dev (${res.catalog_size} models, updated ${res.updated_models})`)
      onRefresh()
    } catch (e) {
      onError(e)
    } finally {
      setSyncingCatalog(false)
    }
  }

  return (
    <div>
      <div className="header"><h1>{t('settings.title')}</h1></div>

      <div className="row-list">
        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.appearance')}</div>
            <div className="row-sub">{t('settings.appearanceSub')}</div>
          </div>
          <select
            className="input"
            aria-label={t('settings.appearance')}
            value={appearance}
            onChange={(e) => {
              const next = e.target.value as 'auto' | 'light' | 'dark'
              onChangeAppearance(next)
              update({ appearance: next })
            }}
          >
            <option value="auto">{t('common.auto')}</option>
            <option value="light">{t('common.light')}</option>
            <option value="dark">{t('common.dark')}</option>
          </select>
        </div>

        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.language')}</div>
            <div className="row-sub">{t('settings.languageSub')}</div>
          </div>
          <select
            className="input"
            aria-label={t('settings.language')}
            value={language}
            onChange={(e) => {
              const next = normalizeLanguagePref(e.target.value)
              onChangeLanguage(next)
              update({ language: next })
            }}
          >
            <option value="auto">{t('settings.languageAuto')}</option>
            {LOCALES.map((loc) => (
              <option key={loc.code} value={loc.code}>{loc.nativeName}</option>
            ))}
          </select>
        </div>

        {status.capabilities.allow_key_access && status.vault?.initialized && (
          <>
            <div className="row">
              <div className="row-main">
                <div className="row-title">{t('vault.settingsTitle')}</div>
                <div className="row-sub">
                  {t('vault.settingsSub', {
                    kdf: currentVaultKDF === 'argon2id' ? 'Argon2id' : 'PBKDF2-SHA256',
                  })}
                </div>
              </div>
              <div className="row-actions">
                <button
                  type="button"
                  className="btn"
                  onClick={() => {
                    setVaultCurPw('')
                    setVaultNewPw('')
                    setVaultConfirmPw('')
                    setVaultErr('')
                    setVaultModalOpen(true)
                  }}
                >
                  {t('vault.changeBtn')}
                </button>
                <button type="button" className="btn ghost" onClick={lockVaultNow}>
                  {t('vault.lockNow')}
                </button>
              </div>
            </div>

            <div className="row">
              <div className="row-main">
                <div className="row-title">{t('vault.kdfTitle')}</div>
                <div className="row-sub">{t('vault.kdfSub')}</div>
              </div>
              <select
                className="select"
                style={{ width: 230 }}
                value={currentVaultKDF}
                onChange={(e) => {
                  const next = e.target.value as 'argon2id' | 'pbkdf2-sha256'
                  if (next === currentVaultKDF) return
                  setKdfPw('')
                  setKdfErr('')
                  setKdfTarget(next)
                }}
              >
                <option value="argon2id">{t('vault.kdfArgon2id')}</option>
                <option value="pbkdf2-sha256">{t('vault.kdfPBKDF2')}</option>
              </select>
            </div>
          </>
        )}

        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.catalog')}</div>
            <div className="row-sub">
              {status.settings.catalog_synced_at
                ? t('settings.catalogSynced', { time: new Date(status.settings.catalog_synced_at).toLocaleString() })
                : t('settings.catalogSub')}
            </div>
          </div>
          <button className="btn" onClick={syncCatalog} disabled={syncingCatalog}>
            {syncingCatalog ? t('common.syncing') : t('settings.syncNow')}
          </button>
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.gatewayPort')}</div>
            <div className="row-sub">{t('settings.gatewayPortSub')}</div>
          </div>
          <div className="row-actions">
            <input {...NO_AUTO_CAP} className="input mono" style={{ width: 90 }} value={port} onChange={(e) => setPort(e.target.value)} />
            <button className="btn" onClick={() => update({ gateway_port: Number(port) })}>{t('common.save')}</button>
          </div>
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.proxy')}</div>
            <div className="row-sub">
              {status.settings.proxy_url
                ? `${status.settings.proxy_url}${status.settings.proxy_username ? ` (${status.settings.proxy_username})` : ''}`
                : t('settings.proxySub')}
            </div>
          </div>
          <div className="row-actions">
            <button type="button" className="btn" onClick={openProxyModal}>
              {t('settings.proxyConfigure')}
            </button>
            <button
              type="button"
              role="switch"
              aria-checked={Boolean(status.settings.proxy_enabled)}
              aria-label={t('settings.proxy')}
              className={`switch ${status.settings.proxy_enabled ? 'on' : ''}`}
              onClick={() => {
                if (!status.settings.proxy_enabled && !status.settings.proxy_url) {
                  openProxyModal()
                  return
                }
                update({ proxy_enabled: !status.settings.proxy_enabled })
              }}
            >
              <span className="switch-thumb" />
            </button>
          </div>
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">
              <span>{t('ext.settingsTitle')}</span>
              {extStatus && (
                <span className={`badge ${extStatus.paired_count > 0 ? 'ok' : ''}`} style={{ marginLeft: 8 }}>
                  {extStatus.paired_count > 0 ? t('ext.pairedBadge') : t('ext.notPairedBadge')}
                </span>
              )}
            </div>
            <div className="row-sub">
              {extStatus && extStatus.paired_count > 0
                ? t('ext.settingsSubPaired', { count: extStatus.paired_count })
                : t('ext.settingsSubUnpaired')}
            </div>
          </div>
          <button type="button" className="btn" onClick={onOpenPairModal}>
            {extStatus && extStatus.paired_count > 0 ? t('ext.manage') : t('ext.pairBtn')}
          </button>
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.launchAtLogin')}</div>
            <div className="row-sub">{t('settings.launchAtLoginSub')}</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={Boolean(status.settings.launch_at_login)}
            aria-label={t('settings.launchAtLogin')}
            className={`switch ${status.settings.launch_at_login ? 'on' : ''}`}
            onClick={() => update({ launch_at_login: !status.settings.launch_at_login })}
          >
            <span className="switch-thumb" />
          </button>
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.directMode')}</div>
            <div className="row-sub">{t('settings.directModeSub')}</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={status.settings.gateway_disabled}
            aria-label={t('settings.directMode')}
            className={`switch ${status.settings.gateway_disabled ? 'on' : ''}`}
            onClick={() => update({ gateway_disabled: !status.settings.gateway_disabled })}
          >
            <span className="switch-thumb" />
          </button>
        </div>
        <div className="row">
          <div className="row-main">
            <div className="row-title">{t('settings.showGateway')}</div>
            <div className="row-sub">{t('settings.showGatewaySub')}</div>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={status.settings.show_gateway_page}
            aria-label={t('settings.showGateway')}
            className={`switch ${status.settings.show_gateway_page ? 'on' : ''}`}
            onClick={() => update({ show_gateway_page: !status.settings.show_gateway_page })}
          >
            <span className="switch-thumb" />
          </button>
        </div>
        {status.capabilities.is_desktop && (
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('settings.liteMode')}</div>
              <div className="row-sub">
                {t('settings.liteModeSub')}
              </div>
            </div>
            <select
              className="input"
              aria-label={t('settings.liteMode')}
              value={String(status.settings.lite_mode_idle_mins || 0)}
              onChange={(e) => update({ lite_mode_idle_mins: Number(e.target.value) })}
            >
              <option value="0">{t('common.off')}</option>
              <option value="5">{t('settings.afterMinutes', { n: 5 })}</option>
              <option value="15">{t('settings.afterMinutes', { n: 15 })}</option>
              <option value="30">{t('settings.afterMinutes', { n: 30 })}</option>
              <option value="60">{t('settings.afterHour')}</option>
              <option value="120">{t('settings.afterHours', { n: 2 })}</option>
            </select>
          </div>
        )}
      </div>

      {proxyModalOpen && (
        <div className="modal-backdrop" onClick={() => !proxySaving && setProxyModalOpen(false)}>
          <form className="modal" onSubmit={saveProxyModal} onClick={(e) => e.stopPropagation()}>
            <div className="header" style={{ marginBottom: 0 }}>
              <h2 style={{ margin: 0 }}>{t('settings.proxyModalTitle')}</h2>
              <button type="button" className="btn" disabled={proxySaving} onClick={handleImportSystemProxy}>
                {t('settings.proxyImportSystem')}
              </button>
            </div>
            {proxyImportNote && (
              <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>{proxyImportNote}</p>
            )}
            <div className="field-group">
              <div className="field-label"><span>{t('settings.proxyUrlLabel')}</span></div>
              <input
                {...NO_AUTO_CAP}
                className="input mono"
                placeholder="http://127.0.0.1:7890 / socks5://127.0.0.1:1080"
                value={proxyUrl}
                onChange={(e) => setProxyUrl(e.target.value)}
                autoFocus
              />
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('settings.proxyUsername')}</span></div>
              <input
                {...NO_AUTO_CAP}
                className="input"
                value={proxyUser}
                onChange={(e) => setProxyUser(e.target.value)}
              />
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('settings.proxyPassword')}</span></div>
              <input
                {...NO_AUTO_CAP}
                className="input"
                type="password"
                placeholder={status.settings.proxy_has_password ? t('settings.proxyPasswordSaved') : ''}
                value={proxyPass}
                onChange={(e) => {
                  setProxyPass(e.target.value)
                  setProxyPassTouched(true)
                }}
              />
            </div>
            <div className="modal-footer">
              <button type="button" className="btn" disabled={proxySaving} onClick={() => setProxyModalOpen(false)}>
                {t('common.cancel')}
              </button>
              <button type="submit" className="btn primary" disabled={proxySaving}>
                {proxySaving ? t('common.saving') : t('common.save')}
              </button>
            </div>
          </form>
        </div>
      )}

      {vaultModalOpen && (
        <div className="modal-backdrop" onClick={() => !vaultSaving && setVaultModalOpen(false)}>
          <form className="modal" onSubmit={submitChangeVaultPassword} onClick={(e) => e.stopPropagation()}>
            <h2 style={{ margin: 0 }}>{t('vault.changeTitle')}</h2>
            <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>{t('vault.changeSub')}</p>
            <div className="field-group">
              <div className="field-label"><span>{t('vault.currentPassword')}</span></div>
              <input
                {...NO_AUTO_CAP}
                className="input"
                type="password"
                value={vaultCurPw}
                onChange={(e) => setVaultCurPw(e.target.value)}
                required
                autoFocus
              />
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('vault.newPassword')}</span></div>
              <input
                {...NO_AUTO_CAP}
                className="input"
                type="password"
                value={vaultNewPw}
                onChange={(e) => setVaultNewPw(e.target.value)}
                required
              />
            </div>
            <div className="field-group">
              <div className="field-label"><span>{t('vault.confirmPassword')}</span></div>
              <input
                {...NO_AUTO_CAP}
                className="input"
                type="password"
                value={vaultConfirmPw}
                onChange={(e) => setVaultConfirmPw(e.target.value)}
                required
              />
            </div>
            {vaultErr && <div style={{ color: 'var(--danger)', fontSize: 13 }}>{vaultErr}</div>}
            <div className="modal-footer">
              <button type="button" className="btn" disabled={vaultSaving} onClick={() => setVaultModalOpen(false)}>
                {t('common.cancel')}
              </button>
              <button type="submit" className="btn primary" disabled={vaultSaving}>
                {vaultSaving ? t('common.saving') : t('common.save')}
              </button>
            </div>
          </form>
        </div>
      )}

      {kdfTarget && (
        <div className="modal-backdrop" onClick={() => !kdfSaving && setKdfTarget(null)}>
          <form className="modal" onSubmit={submitChangeKDF} onClick={(e) => e.stopPropagation()}>
            <h2 style={{ margin: 0 }}>{t('vault.kdfModalTitle')}</h2>
            <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>
              {t('vault.kdfModalSub', {
                kdf: kdfTarget === 'argon2id' ? 'Argon2id (64 MiB)' : 'PBKDF2-SHA256 (600,000)',
              })}
            </p>
            <div className="field-group">
              <div className="field-label"><span>{t('vault.currentPassword')}</span></div>
              <input
                {...NO_AUTO_CAP}
                className="input"
                type="password"
                value={kdfPw}
                onChange={(e) => setKdfPw(e.target.value)}
                required
                autoFocus
              />
            </div>
            {kdfErr && <div style={{ color: 'var(--danger)', fontSize: 13 }}>{kdfErr}</div>}
            <div className="modal-footer">
              <button type="button" className="btn" disabled={kdfSaving} onClick={() => setKdfTarget(null)}>
                {t('common.cancel')}
              </button>
              <button type="submit" className="btn primary" disabled={kdfSaving}>
                {kdfSaving ? t('common.saving') : t('common.save')}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  )
}

function BackupPage({
  agents,
  homeDir,
  isDesktop,
  vaultInitialized,
  onRefreshAll,
  onNotify,
  onError,
}: {
  agents: AgentItem[]
  homeDir?: string
  isDesktop?: boolean
  vaultInitialized?: boolean
  onRefreshAll: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [overview, setOverview] = useState<BackupsOverview | null>(null)
  const [includeKeys, setIncludeKeys] = useState(true)
  const [busy, setBusy] = useState(false)
  const [showBrowse, setShowBrowse] = useState(false)
  const [restoreScope, setRestoreScope] = useState<RestoreScope>('all')
  const [mapHomeDir, setMapHomeDir] = useState(false)
  const [importPassword, setImportPassword] = useState('')
  const [exportModalOpen, setExportModalOpen] = useState(false)
  const [exportEncrypt, setExportEncrypt] = useState(true)
  const [exportMasterPw, setExportMasterPw] = useState('')
  const [exportPw, setExportPw] = useState('')
  const [exportPwConfirm, setExportPwConfirm] = useState('')
  const [exportErr, setExportErr] = useState('')
  const [confirmAction, setConfirmAction] = useState<{
    title: string
    message: string
    confirmLabel: string
    danger?: boolean
    showScope?: boolean
    encrypted?: boolean
    sourceOS?: string
    sourceHomeDir?: string
    run: (scope: RestoreScope, mapHome: boolean, decryptPassword: string) => Promise<void>
  } | null>(null)
  const importRef = useRef<HTMLInputElement | null>(null)

  const load = useCallback(async () => {
    try {
      const res = await api.backups()
      setOverview(res)
      if (!res.allow_key_access) {
        setIncludeKeys(false)
      }
    } catch (e) {
      onError(e)
    }
  }, [onError])

  useEffect(() => {
    load()
  }, [load])

  const updateSettings = async (patch: Partial<BackupSettings>) => {
    try {
      await api.updateBackupSettings(patch)
      await load()
    } catch (e) {
      onError(e)
    }
  }

  const doExport = () => {
    setExportEncrypt(true)
    setExportMasterPw('')
    setExportPw('')
    setExportPwConfirm('')
    setExportErr('')
    setExportModalOpen(true)
  }

  const submitExportModal = async (e: React.FormEvent) => {
    e.preventDefault()
    setExportErr('')
    if (exportEncrypt) {
      if (exportPw.length < 6) {
        setExportErr(t('vault.errTooShort'))
        return
      }
      if (exportPw !== exportPwConfirm) {
        setExportErr(t('vault.errMismatch'))
        return
      }
    }
    const needMasterVerify = Boolean(vaultInitialized && (exportEncrypt || includeKeys))
    if (needMasterVerify && !exportMasterPw) {
      setExportErr(t('backup.exportMasterRequired'))
      return
    }
    setBusy(true)
    try {
      const payload = {
        include_keys: includeKeys,
        encrypt: exportEncrypt,
        master_password: exportMasterPw,
        export_password: exportEncrypt ? exportPw : undefined,
      }
      if (isDesktop) {
        const res = await api.exportAppBackupToFile(payload)
        setExportModalOpen(false)
        if (!res.cancelled) {
          onNotify(t('backup.exported', { filename: res.path || res.filename || '0key-backup.json' }))
        }
        return
      }
      const { filename, text } = await api.exportAppBackup(payload)
      setExportModalOpen(false)
      const blob = new Blob([text], { type: 'application/json;charset=utf-8' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = filename
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(url)
      onNotify(t('backup.exported', { filename }))
    } catch (err) {
      setExportErr(err instanceof APIError ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  const doImportFile = async (file: File) => {
    let text = ''
    let sourceOS: string | undefined
    let sourceHomeDir: string | undefined
    let encrypted = false
    try {
      text = await file.text()
      const parsed = JSON.parse(text) as { os?: unknown; home_dir?: unknown; encrypted?: unknown }
      if (typeof parsed?.os === 'string' && parsed.os.trim()) sourceOS = parsed.os.trim()
      if (typeof parsed?.home_dir === 'string' && parsed.home_dir.trim()) sourceHomeDir = parsed.home_dir.trim()
      if (parsed?.encrypted === true) encrypted = true
    } catch {
      // Let the backend validate and return a clear error if invalid JSON.
    }
    const currentOS = overview?.current_os
    const crossOS = Boolean(sourceOS && currentOS && sourceOS !== currentOS)
    setRestoreScope('all')
    setMapHomeDir(crossOS)
    setImportPassword('')
    setConfirmAction({
      title: t('backup.importTitle'),
      message: t('backup.importConfirm', { name: file.name }),
      confirmLabel: t('common.restore'),
      showScope: true,
      encrypted,
      sourceOS,
      sourceHomeDir,
      run: async (scope, mapHome, decryptPassword) => {
        setBusy(true)
        try {
          const payload = text || (await file.text())
          const res = await api.importAppBackup(payload, {
            scope,
            map_home_dir: mapHome,
            decrypt_password: decryptPassword || undefined,
          })
          if (scope === 'providers') {
            onNotify(t('backup.importedProviders', { providers: res.providers }))
          } else if (scope === 'agents') {
            onNotify(t('backup.importedAgents', { agents: res.agents }))
          } else {
            onNotify(t('backup.imported', { providers: res.providers, agents: res.agents }))
          }
          await load()
          onRefreshAll()
        } catch (e) {
          onError(e)
        } finally {
          setBusy(false)
        }
      },
    })
  }

  const doCreateAppBackup = async () => {
    setBusy(true)
    try {
      await api.createAppBackup(true)
      await load()
    } catch (e) {
      onError(e)
    } finally {
      setBusy(false)
    }
  }

  const doRestoreAppBackup = (b: AppBackupEntry) => {
    const currentOS = overview?.current_os
    const crossOS = Boolean(b.os && currentOS && b.os !== currentOS)
    setRestoreScope('all')
    setMapHomeDir(crossOS)
    setConfirmAction({
      title: t('backup.restoreTitle'),
      message: t('backup.restoreConfirm'),
      confirmLabel: t('common.restore'),
      showScope: true,
      sourceOS: b.os,
      sourceHomeDir: b.home_dir,
      run: async (scope, mapHome) => {
        setBusy(true)
        try {
          await api.restoreAppBackup(b.id, { scope, map_home_dir: mapHome })
          onNotify(t('backup.restored', { id: b.id }))
          await load()
          onRefreshAll()
        } catch (e) {
          onError(e)
        } finally {
          setBusy(false)
        }
      },
    })
  }

  const doDeleteAppBackup = async (id: string) => {
    setBusy(true)
    try {
      await api.deleteAppBackup(id)
      await load()
    } catch (e) {
      onError(e)
    } finally {
      setBusy(false)
    }
  }

  const doSnapshotAgents = async () => {
    setBusy(true)
    try {
      const res = await api.snapshotAgentConfigs()
      const count = res.created?.length || 0
      onNotify(t('backup.snapshotted', { count }))
      await load()
    } catch (e) {
      onError(e)
    } finally {
      setBusy(false)
    }
  }

  const cfg = overview?.settings
  const appBackups = overview?.app_backups || []
  const allowKeys = overview?.allow_key_access ?? false
  const configurableAgents = agents.filter((a) => !a.hidden && a.config_path)

  return (
    <div>
      <div className="header">
        <h1>{t('backup.title')}</h1>
      </div>

      {/* Top section: 0key Configuration Export, Restore, Auto-backup Settings & List */}
      <div className="section" style={{ marginTop: 0 }}>
        <h3 className="section-title">{t('backup.0keySection')}</h3>
        <div className="row-list">
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('backup.exportImport')}</div>
              <div className="row-sub">
                {t('backup.exportImportSub')}
              </div>
              {allowKeys && (
                <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, marginTop: 6, fontSize: 12, color: 'var(--muted)', cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={includeKeys}
                    onChange={(e) => setIncludeKeys(e.target.checked)}
                  />
                  {t('backup.includeKeys')}
                </label>
              )}
            </div>
            <div className="row-actions">
              <button className="btn" disabled={busy} onClick={doExport}>
                {t('common.export')}
              </button>
              <button className="btn" disabled={busy} onClick={() => importRef.current?.click()}>
                {t('common.import')}
              </button>
              <button className="btn" disabled={busy} onClick={doCreateAppBackup}>
                {t('backup.backupNow')}
              </button>
              <input
                ref={importRef}
                type="file"
                accept=".json,application/json"
                style={{ display: 'none' }}
                onChange={(e) => {
                  const f = e.target.files?.[0]
                  e.target.value = ''
                  if (f) doImportFile(f)
                }}
              />
            </div>
          </div>

          {cfg && (
            <div className="row">
              <div className="row-main">
                <div className="row-title">{t('backup.configBackups')}</div>
                <div className="row-sub">
                  {t('backup.configBackupsSub')}
                  {overview?.app_backups_dir ? ` · ${shortenHome(overview.app_backups_dir, homeDir)}` : ''}
                </div>
              </div>
              <div className="row-actions">
                <select
                  className="input"
                  aria-label={t('backup.configBackups')}
                  value={String(cfg.app_backup_retain_count)}
                  onChange={(e) => updateSettings({ app_backup_retain_count: Number(e.target.value) })}
                >
                  <option value="10">{t('backup.keepN', { n: 10 })}</option>
                  <option value="20">{t('backup.keepN', { n: 20 })}</option>
                  <option value="50">{t('backup.keepN', { n: 50 })}</option>
                  <option value="100">{t('backup.keepN', { n: 100 })}</option>
                  <option value="0">{t('backup.keepAll')}</option>
                </select>
                <button className="btn" onClick={() => setShowBrowse(true)}>
                  {t('common.browse')}{appBackups.length > 0 ? ` (${appBackups.length})` : ''}
                </button>
              </div>
            </div>
          )}
        </div>
      </div>

      {/* Bottom section: Agent Config Backup Settings (snapshots live in each agent's History) */}
      <div className="section">
        <h3 className="section-title">{t('backup.agentSection')}</h3>

        {cfg && (
          <div className="row-list">
            <div className="row">
              <div className="row-main">
                <div className="row-title">{t('backup.backupAllAgents')}</div>
                <div className="row-sub">{t('backup.backupAllAgentsSub')}</div>
              </div>
              <div className="row-actions">
                <button className="btn" disabled={busy || configurableAgents.length === 0} onClick={doSnapshotAgents}>
                  {t('backup.backupAction')}
                </button>
              </div>
            </div>
            <div className="row">
              <div className="row-main">
                <div className="row-title">{t('backup.autoBackup')}</div>
                <div className="row-sub">
                  {t('backup.autoBackupSub')}
                  {overview?.agent_backups_dir ? ` · ${shortenHome(overview.agent_backups_dir, homeDir)}` : ''}
                </div>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={cfg.agent_backup_enabled}
                className={`switch ${cfg.agent_backup_enabled ? 'on' : ''}`}
                onClick={() => updateSettings({ agent_backup_enabled: !cfg.agent_backup_enabled })}
              >
                <span className="switch-thumb" />
              </button>
            </div>
            <div className="row">
              <div className="row-main">
                <div className="row-title">{t('backup.retention')}</div>
                <div className="row-sub">{t('backup.retentionSub')}</div>
              </div>
              <select
                className="input"
                aria-label={t('backup.retention')}
                value={String(cfg.agent_backup_retain_count)}
                onChange={(e) => updateSettings({ agent_backup_retain_count: Number(e.target.value) })}
              >
                <option value="10">{t('backup.keepN', { n: 10 })}</option>
                <option value="20">{t('backup.keepN', { n: 20 })}</option>
                <option value="50">{t('backup.keepN', { n: 50 })}</option>
                <option value="100">{t('backup.keepN', { n: 100 })}</option>
                <option value="0">{t('backup.keepAll')}</option>
              </select>
            </div>
          </div>
        )}
        <p className="row-sub" style={{ marginTop: 8, whiteSpace: 'normal' }}>
          {t('backup.historyHint')}
        </p>
      </div>

      {showBrowse && (
        <div className="modal-backdrop" onClick={() => setShowBrowse(false)}>
          <div className="modal" style={{ maxWidth: 660 }} onClick={(e) => e.stopPropagation()}>
            <div className="header" style={{ marginBottom: 0 }}>
              <h2 style={{ margin: 0 }}>{t('backup.browseTitle')}</h2>
              <div className="row-actions">
                <button type="button" className="btn" disabled={busy} onClick={doCreateAppBackup}>
                  {t('backup.backupNow')}
                </button>
                <button type="button" className="btn ghost" onClick={() => setShowBrowse(false)}>
                  {t('common.close')}
                </button>
              </div>
            </div>
            <div className="row-list" style={{ maxHeight: 440, overflowY: 'auto' }}>
              {appBackups.length === 0 && (
                <div className="row">
                  <span className="row-sub">{t('backup.noBackups')}</span>
                </div>
              )}
              {appBackups.map((b) => (
                <div key={b.id} className="row">
                  <div className="row-main">
                    <div className="row-title">{formatAppBackupSummary(b.summary, t)}</div>
                    <div className="row-sub">
                      {new Date(b.timestamp).toLocaleString()}
                      {b.os ? ` · ${formatOSName(b.os)}` : ''} · {b.providers} {t('nav.providers')} · {b.keys} {t('backup.keysUnit')} · {b.models} {t('key.models')} · {b.agents} {t('nav.agents')}
                    </div>
                  </div>
                  <div className="row-actions">
                    <button
                      type="button"
                      className="btn"
                      disabled={busy}
                      onClick={() => doRestoreAppBackup(b)}
                    >
                      {t('common.restore')}
                    </button>
                    <button type="button" className="btn danger" disabled={busy} onClick={() => doDeleteAppBackup(b.id)}>
                      {t('common.delete')}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      {confirmAction && (
        <div className="modal-backdrop" onClick={() => !busy && setConfirmAction(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{confirmAction.title}</h2>
            <p className="row-sub" style={{ whiteSpace: 'normal', fontSize: 13, margin: 0 }}>
              {confirmAction.message}
            </p>
            {confirmAction.showScope && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 4 }}>
                <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--muted)' }}>
                  {t('backup.scopeLabel')}
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  {(['all', 'providers', 'agents'] as const).map((sc) => (
                    <label
                      key={sc}
                      style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, cursor: 'pointer' }}
                    >
                      <input
                        type="radio"
                        name="restore-scope"
                        checked={restoreScope === sc}
                        onChange={() => setRestoreScope(sc)}
                      />
                      <span>
                        {sc === 'all'
                          ? t('backup.scopeAll')
                          : sc === 'providers'
                            ? t('backup.scopeProviders')
                            : t('backup.scopeAgents')}
                      </span>
                    </label>
                  ))}
                </div>
                {restoreScope === 'agents' && (
                  <div className="row-sub" style={{ whiteSpace: 'normal', fontSize: 12 }}>
                    {t('backup.scopeAgentsHint')}
                  </div>
                )}
              </div>
            )}
            {confirmAction.showScope &&
              restoreScope !== 'providers' &&
              confirmAction.sourceOS &&
              overview?.current_os &&
              confirmAction.sourceOS !== overview.current_os && (
                <div
                  style={{
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 8,
                    padding: '10px 12px',
                    borderRadius: 8,
                    background: 'var(--bg-subtle, rgba(245, 158, 11, 0.1))',
                    border: '1px solid var(--border)',
                  }}
                >
                  <div style={{ fontSize: 12, lineHeight: 1.5, color: 'var(--fg)' }}>
                    {t('backup.crossOsWarning', {
                      sourceOS: formatOSName(confirmAction.sourceOS),
                      targetOS: formatOSName(overview.current_os),
                    })}
                  </div>
                  <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, cursor: 'pointer' }}>
                    <input
                      type="checkbox"
                      checked={mapHomeDir}
                      onChange={(e) => setMapHomeDir(e.target.checked)}
                    />
                    <span>
                      {confirmAction.sourceHomeDir && (overview.current_home_dir || homeDir)
                        ? t('backup.mapHomeDir', {
                            sourceHome: confirmAction.sourceHomeDir,
                            targetHome: overview.current_home_dir || homeDir || '',
                          })
                        : t('backup.mapHomeDirGeneric')}
                    </span>
                  </label>
                </div>
              )}
            {confirmAction.encrypted && (
              <div className="field-group" style={{ marginTop: 4 }}>
                <div className="field-label"><span>{t('backup.decryptPasswordLabel')}</span></div>
                <input
                  {...NO_AUTO_CAP}
                  className="input"
                  type="password"
                  placeholder={t('backup.decryptPasswordPlaceholder')}
                  value={importPassword}
                  onChange={(e) => setImportPassword(e.target.value)}
                  autoFocus
                />
              </div>
            )}
            <div className="modal-footer">
              <button type="button" className="btn" disabled={busy} onClick={() => setConfirmAction(null)}>
                {t('common.cancel')}
              </button>
              <button
                type="button"
                className={`btn ${confirmAction.danger ? 'danger' : 'primary'}`}
                disabled={busy || (Boolean(confirmAction.encrypted) && !importPassword)}
                onClick={async () => {
                  const fn = confirmAction.run
                  const selectedScope = restoreScope
                  const pw = importPassword
                  const shouldMapHome =
                    selectedScope !== 'providers' &&
                    Boolean(
                      confirmAction.sourceOS &&
                        overview?.current_os &&
                        confirmAction.sourceOS !== overview.current_os &&
                        mapHomeDir,
                    )
                  setConfirmAction(null)
                  await fn(selectedScope, shouldMapHome, pw)
                }}
              >
                {confirmAction.confirmLabel}
              </button>
            </div>
          </div>
        </div>
      )}

      {exportModalOpen && (
        <div className="modal-backdrop" onClick={() => !busy && setExportModalOpen(false)}>
          <form className="modal" onSubmit={submitExportModal} onClick={(e) => e.stopPropagation()}>
            <h2 style={{ margin: 0 }}>{t('backup.exportModalTitle')}</h2>
            <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>{t('backup.exportModalDesc')}</p>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={exportEncrypt}
                onChange={(e) => setExportEncrypt(e.target.checked)}
              />
              <span>{t('backup.exportEncryptLabel')}</span>
            </label>
            {vaultInitialized && (exportEncrypt || includeKeys) && (
              <div className="field-group">
                <div className="field-label"><span>{t('vault.currentPassword')}</span></div>
                <input
                  {...NO_AUTO_CAP}
                  className="input"
                  type="password"
                  placeholder={t('backup.exportMasterPlaceholder')}
                  value={exportMasterPw}
                  onChange={(e) => setExportMasterPw(e.target.value)}
                  required
                  autoFocus
                />
              </div>
            )}
            {exportEncrypt && (
              <>
                <div className="field-group">
                  <div className="field-label"><span>{t('backup.exportPasswordLabel')}</span></div>
                  <input
                    {...NO_AUTO_CAP}
                    className="input"
                    type="password"
                    placeholder={t('backup.exportPasswordPlaceholder')}
                    value={exportPw}
                    onChange={(e) => setExportPw(e.target.value)}
                    required
                  />
                </div>
                <div className="field-group">
                  <div className="field-label"><span>{t('backup.exportPasswordConfirm')}</span></div>
                  <input
                    {...NO_AUTO_CAP}
                    className="input"
                    type="password"
                    value={exportPwConfirm}
                    onChange={(e) => setExportPwConfirm(e.target.value)}
                    required
                  />
                </div>
              </>
            )}
            {exportErr && <div style={{ color: 'var(--danger)', fontSize: 13 }}>{exportErr}</div>}
            <div className="modal-footer">
              <button type="button" className="btn" disabled={busy} onClick={() => setExportModalOpen(false)}>
                {t('common.cancel')}
              </button>
              <button type="submit" className="btn primary" disabled={busy}>
                {busy ? t('common.saving') : t('common.export')}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  )
}

function formatOSName(os?: string): string {
  switch ((os || '').toLowerCase()) {
    case 'darwin': return 'macOS'
    case 'windows': return 'Windows'
    case 'linux': return 'Linux'
    default: return os || ''
  }
}

function formatAppBackupSummaryPart(part: string, t: TranslateFn): string {
  switch (part) {
    case 'Manual backup': return t('backup.sum.manual')
    case 'Before restore': return t('backup.sum.beforeRestore')
    case 'Automatic backup': return t('backup.sum.automatic')
    case 'Exported configuration': return t('backup.sum.exported')
    case 'Restored backup': return t('backup.sum.restored')
    case 'Updated configuration': return t('backup.sum.updatedConfig')
    case 'Updated settings': return t('backup.sum.updatedSettings')
    case 'Updated backup settings': return t('backup.sum.updatedBackupSettings')
  }
  let m: RegExpExecArray | null
  if ((m = /^Added provider (.+)$/.exec(part))) return t('backup.sum.addedProvider', { name: m[1] })
  if ((m = /^Renamed provider (.+) to (.+)$/.exec(part))) return t('backup.sum.renamedProvider', { old: m[1], new: m[2] })
  if ((m = /^Disabled provider (.+)$/.exec(part))) return t('backup.sum.disabledProvider', { name: m[1] })
  if ((m = /^Enabled provider (.+)$/.exec(part))) return t('backup.sum.enabledProvider', { name: m[1] })
  if ((m = /^Deleted provider (.+)$/.exec(part))) return t('backup.sum.deletedProvider', { name: m[1] })
  if ((m = /^Added key (.+)$/.exec(part))) return t('backup.sum.addedKey', { name: m[1] })
  if ((m = /^Renamed key (.+) to (.+)$/.exec(part))) return t('backup.sum.renamedKey', { old: m[1], new: m[2] })
  if ((m = /^Updated group for (.+)$/.exec(part))) return t('backup.sum.updatedGroup', { name: m[1] })
  if ((m = /^Disabled key (.+)$/.exec(part))) return t('backup.sum.disabledKey', { name: m[1] })
  if ((m = /^Enabled key (.+)$/.exec(part))) return t('backup.sum.enabledKey', { name: m[1] })
  if ((m = /^Synced (\d+) models for (.+)$/.exec(part))) return t('backup.sum.syncedModels', { count: m[1], name: m[2] })
  if ((m = /^Enabled (\d+) models? in (.+)$/.exec(part))) return t('backup.sum.enabledModels', { count: m[1], name: m[2] })
  if ((m = /^Disabled (\d+) models? in (.+)$/.exec(part))) return t('backup.sum.disabledModels', { count: m[1], name: m[2] })
  if ((m = /^Deleted key (.+)$/.exec(part))) return t('backup.sum.deletedKey', { name: m[1] })
  if ((m = /^Added agent (.+)$/.exec(part))) return t('backup.sum.addedAgent', { name: m[1] })
  if ((m = /^Renamed agent (.+) to (.+)$/.exec(part))) return t('backup.sum.renamedAgent', { old: m[1], new: m[2] })
  if ((m = /^Enabled agent (.+)$/.exec(part))) return t('backup.sum.enabledAgent', { name: m[1] })
  if ((m = /^Disabled agent (.+)$/.exec(part))) return t('backup.sum.disabledAgent', { name: m[1] })
  if ((m = /^Hid agent (.+)$/.exec(part))) return t('backup.sum.hidAgent', { name: m[1] })
  if ((m = /^Unhid agent (.+)$/.exec(part))) return t('backup.sum.unhidAgent', { name: m[1] })
  if ((m = /^Switched (.+) to (.+)$/.exec(part))) return t('backup.sum.switchedModel', { name: m[1], model: m[2] })
  if ((m = /^Cleared default model for (.+)$/.exec(part))) return t('backup.sum.clearedDefaultModel', { name: m[1] })
  if ((m = /^Hid (\d+) models? in (.+)$/.exec(part))) return t('backup.sum.hidModels', { count: m[1], name: m[2] })
  if ((m = /^Restored (\d+) models? in (.+)$/.exec(part))) return t('backup.sum.restoredModels', { count: m[1], name: m[2] })
  if ((m = /^Updated config path for (.+)$/.exec(part))) return t('backup.sum.updatedConfigPath', { name: m[1] })
  if ((m = /^Deleted agent (.+)$/.exec(part))) return t('backup.sum.deletedAgent', { name: m[1] })
  return part
}

function formatAppBackupSummary(summary: string | undefined, t: TranslateFn): string {
  const raw = (summary || '').trim()
  if (!raw) return t('backup.sum.manual')
  let moreSuffix = ''
  let body = raw
  const moreMatch = / \(\+(\d+) more\)$/.exec(body)
  if (moreMatch) {
    moreSuffix = t('backup.sum.more', { count: moreMatch[1] })
    body = body.slice(0, moreMatch.index)
  }
  const parts = body.split('; ').map((p) => formatAppBackupSummaryPart(p.trim(), t))
  return parts.join('; ') + moreSuffix
}

function formatHistoryAction(h: HistoryEntry, t: TranslateFn): string {
  const summary = (h.summary || '').trim()
  if (h.action === 'pre-restore') return t('history.act.preRestore')
  if (h.action === 'manual') return t('history.act.manual')
  if (h.action === 'rotate-key') return t('history.act.rotateKey')
  let m: RegExpExecArray | null
  if ((m = /^copied models from (.+)$/i.exec(summary))) return t('history.act.copiedModels', { name: m[1] })
  if ((m = /^merged models from (.+)$/i.exec(summary))) return t('history.act.mergedModels', { name: m[1] })
  if ((m = /^(?:set|switch) default model(?: to)? (.+)$/i.exec(summary))) return t('history.act.switchedModel', { model: m[1] })
  if (/^enabled management$/i.test(summary) || /^enable /i.test(summary)) return t('history.act.enabledManagement')
  if (summary && !summary.startsWith('update ') && !summary.startsWith('apply ')) {
    return summary.charAt(0).toUpperCase() + summary.slice(1)
  }
  return t('history.act.updatedConfig')
}

function AgentHistoryModal({
  agent,
  onClose,
  onRefresh,
  onNotify,
  onError,
}: {
  agent: AgentItem
  onClose: () => void
  onRefresh: () => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [entries, setEntries] = useState<HistoryEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [confirmState, setConfirmState] = useState<{
    title: string
    message: string
    confirmLabel: string
    danger?: boolean
    run: () => Promise<void>
  } | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await api.history(agent.id)
      setEntries(res.history || [])
    } catch (e) {
      onError(e)
    } finally {
      setLoading(false)
    }
  }, [agent.id, onError])

  useEffect(() => {
    load()
  }, [load])

  const doBackupNow = async () => {
    setBusy(true)
    try {
      await api.snapshotAgentConfigs(agent.id)
      await load()
    } catch (e) {
      onError(e)
    } finally {
      setBusy(false)
    }
  }

  const doRestore = (id: string) => {
    setConfirmState({
      title: t('history.restoreTitle', { name: agent.name }),
      message: t('history.restoreConfirm', { name: agent.name }),
      confirmLabel: t('common.restore'),
      run: async () => {
        setBusy(true)
        try {
          await api.restoreHistory(id)
          onNotify(t('history.restored', { name: agent.name }))
          await load()
          onRefresh()
        } catch (e) {
          onError(e)
        } finally {
          setBusy(false)
        }
      },
    })
  }

  const doDelete = async (id: string) => {
    setBusy(true)
    try {
      await api.deleteHistory(id)
      await load()
    } catch (e) {
      onError(e)
    } finally {
      setBusy(false)
    }
  }

  const doDeleteAll = () => {
    setConfirmState({
      title: t('history.deleteAllTitle', { name: agent.name }),
      message: t('history.deleteAllConfirm', { count: entries.length, name: agent.name }),
      confirmLabel: t('common.deleteAll'),
      danger: true,
      run: async () => {
        setBusy(true)
        try {
          await api.deleteAllHistory(agent.id)
          await load()
        } catch (e) {
          onError(e)
        } finally {
          setBusy(false)
        }
      },
    })
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal" style={{ maxWidth: 620 }} onClick={(e) => e.stopPropagation()}>
        <div className="header" style={{ marginBottom: 0 }}>
          <h2 style={{ margin: 0 }}>{t('history.title', { name: agent.name })}</h2>
          <div className="row-actions">
            {agent.config_path && (
              <button type="button" className="btn" disabled={busy} onClick={doBackupNow}>
                {t('backup.backupNow')}
              </button>
            )}
            <button
              type="button"
              className="btn danger"
              disabled={busy || entries.length === 0}
              onClick={doDeleteAll}
            >
              {t('common.deleteAll')}
            </button>
            <button type="button" className="btn ghost" onClick={onClose}>{t('common.close')}</button>
          </div>
        </div>

        {confirmState ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div style={{ fontWeight: 600 }}>{confirmState.title}</div>
            <p className="row-sub" style={{ whiteSpace: 'normal', fontSize: 13, margin: 0 }}>
              {confirmState.message}
            </p>
            <div className="modal-footer">
              <button type="button" className="btn" disabled={busy} onClick={() => setConfirmState(null)}>
                {t('common.cancel')}
              </button>
              <button
                type="button"
                className={`btn ${confirmState.danger ? 'danger' : 'primary'}`}
                disabled={busy}
                onClick={async () => {
                  const fn = confirmState.run
                  setConfirmState(null)
                  await fn()
                }}
              >
                {confirmState.confirmLabel}
              </button>
            </div>
          </div>
        ) : (
          <div className="row-list" style={{ maxHeight: 420, overflowY: 'auto' }}>
            {loading && (
              <div className="row">
                <span className="row-sub">{t('history.loading')}</span>
              </div>
            )}
            {!loading && entries.length === 0 && (
              <div className="row">
                <span className="row-sub">{t('history.empty', { name: agent.name })}</span>
              </div>
            )}
            {!loading && entries.map((h) => (
              <div key={h.id} className="row">
                <div className="row-main">
                  <div className="row-title">{formatHistoryAction(h, t)}</div>
                  <div className="row-sub">{new Date(h.timestamp).toLocaleString()}</div>
                </div>
                <div className="row-actions">
                  <button type="button" className="btn" disabled={busy} onClick={() => doRestore(h.id)}>
                    {t('common.restore')}
                  </button>
                  <button type="button" className="btn danger" disabled={busy} onClick={() => doDelete(h.id)}>
                    {t('common.delete')}
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  )
}


function ExtensionPairModal({
  extStatus,
  onClose,
  onUpdated,
  onNotify,
  onError,
}: {
  extStatus: ExtensionStatus | null
  onClose: () => void
  onUpdated: (next: ExtensionStatus) => void
  onNotify: (msg: string) => void
  onError: (e: unknown) => void
}) {
  const { t } = useI18n()
  const [status, setStatus] = useState<ExtensionStatus | null>(extStatus)
  const [extId, setExtId] = useState('')
  const [browser, setBrowser] = useState('all')
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')

  useEffect(() => {
    api.extensionStatus().then((st) => {
      setStatus(st)
      onUpdated(st)
    }).catch(() => {})
  }, [onUpdated])

  const pairedBrowsers = (status?.browsers || []).filter((b) => b.installed)

  const handlePair = async (e: React.FormEvent) => {
    e.preventDefault()
    const trimmed = extId.trim()
    if (!trimmed) return
    setBusy(true)
    setErrMsg('')
    try {
      const res = await api.installExtensionHost({
        browsers: [browser],
        extension_id: trimmed,
      })
      setStatus(res.status)
      onUpdated(res.status)
      setExtId('')
      onNotify(t('ext.pairedSuccess', { count: res.status.paired_count }))
    } catch (err) {
      const msg = err instanceof APIError ? err.message : String(err)
      setErrMsg(msg)
    } finally {
      setBusy(false)
    }
  }

  const handleUnpairAll = async () => {
    setBusy(true)
    setErrMsg('')
    try {
      const res = await api.uninstallExtensionHost(['all'])
      setStatus(res.status)
      onUpdated(res.status)
      onNotify(t('ext.unpairedSuccess'))
    } catch (err) {
      onError(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="modal-backdrop" onClick={() => !busy && onClose()}>
      <form className="modal" onSubmit={handlePair} onClick={(e) => e.stopPropagation()}>
        <div className="header" style={{ marginBottom: 0 }}>
          <h2 style={{ margin: 0 }}>{t('ext.modalTitle')}</h2>
          {status && (
            <span className={`badge ${status.paired_count > 0 ? 'ok' : ''}`}>
              {status.paired_count > 0 ? t('ext.pairedBadge') : t('ext.notPairedBadge')}
            </span>
          )}
        </div>

        <p className="row-sub" style={{ margin: 0, whiteSpace: 'normal' }}>
          {t('ext.modalDesc')}
        </p>

        <div className="ext-steps">
          <div className="ext-steps-title">{t('ext.stepsTitle')}</div>
          <div>{t('ext.step1')}</div>
          <div>{t('ext.step2')}</div>
          <div>{t('ext.step3')}</div>
        </div>

        <div className="field-group">
          <div className="field-label"><span>{t('ext.extensionIdLabel')}</span></div>
          <input
            {...NO_AUTO_CAP}
            className="input mono"
            placeholder={t('ext.extensionIdPlaceholder')}
            value={extId}
            onChange={(e) => {
              setExtId(e.target.value)
              if (errMsg) setErrMsg('')
            }}
            required
            autoFocus
          />
        </div>

        <div className="field-group">
          <div className="field-label"><span>{t('ext.browsersLabel')}</span></div>
          <select className="input" value={browser} onChange={(e) => setBrowser(e.target.value)}>
            <option value="all">{t('ext.allBrowsers')}</option>
            {(status?.supported_browsers || ['chrome', 'edge', 'chromium', 'brave']).map((b) => (
              <option key={b} value={b}>{b}</option>
            ))}
          </select>
        </div>

        {errMsg && (
          <p style={{ margin: 0, color: 'var(--danger)', fontSize: 13 }}>{errMsg}</p>
        )}

        {pairedBrowsers.length > 0 && (
          <div className="ext-paired-list">
            <div className="ext-steps-title">{t('ext.registeredSection')}</div>
            {pairedBrowsers.map((b) => (
              <div key={b.browser} className="ext-paired-item">
                <span className="ext-dot" />
                <strong>{b.browser}</strong>
                <span className="row-sub mono" style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis' }}>
                  {(b.allowed_origins || []).map((o) => o.replace(/^chrome-extension:\/\//, '').replace(/\/$/, '')).join(', ')}
                </span>
              </div>
            ))}
          </div>
        )}

        <div className="modal-footer">
          {pairedBrowsers.length > 0 && (
            <button type="button" className="btn danger" style={{ marginRight: 'auto' }} disabled={busy} onClick={handleUnpairAll}>
              {t('ext.unpairAll')}
            </button>
          )}
          <button type="button" className="btn" disabled={busy} onClick={onClose}>{t('common.close')}</button>
          <button type="submit" className="btn primary" disabled={busy || !extId.trim()}>
            {busy ? t('ext.pairing') : t('ext.pairSubmit')}
          </button>
        </div>
      </form>
    </div>
  )
}

function AboutPage({
  status,
  onNotify,
}: {
  status: StatusResponse | null
  onNotify: (msg: string) => void
}) {
  const { t } = useI18n()
  const version = status?.app?.version || 'dev'
  const platform = status?.app ? `${status.app.os} / ${status.app.arch}` : '—'
  const configDir = status?.app?.config_dir || '—'
  const backupDir = status?.app?.backup_dir || '—'

  const copyText = (val: string) => {
    if (!val || val === '—') return
    navigator.clipboard?.writeText(val).then(() => onNotify(t('common.copied'))).catch(() => {})
  }

  return (
    <div>
      <div className="header">
        <h1>{t('about.title')}</h1>
      </div>

      <div className="section">
        <div className="row-list">
          <div className="row" style={{ padding: '18px 16px' }}>
            <div className="row-main" style={{ gap: 6 }}>
              <BrandLogo iconSize={34} fontSize={22} />
              <div className="row-sub" style={{ whiteSpace: 'normal', marginTop: 4 }}>
                {t('about.tagline')}
              </div>
            </div>
            <span className="badge ok mono">{version}</span>
          </div>
        </div>
      </div>

      <div className="section">
        <div className="section-title">{t('about.systemInfo')}</div>
        <div className="row-list">
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('about.version')}</div>
            </div>
            <span className="row-sub mono">{version}</span>
          </div>
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('about.platform')}</div>
            </div>
            <span className="row-sub mono">{platform}</span>
          </div>
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('about.configDir')}</div>
              <div className="row-sub mono">{configDir}</div>
            </div>
            {configDir !== '—' && (
              <button className="btn ghost" onClick={() => copyText(configDir)}>{t('common.copy')}</button>
            )}
          </div>
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('about.backupDir')}</div>
              <div className="row-sub mono">{backupDir}</div>
            </div>
            {backupDir !== '—' && (
              <button className="btn ghost" onClick={() => copyText(backupDir)}>{t('common.copy')}</button>
            )}
          </div>
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('about.supportedAgents')}</div>
              <div className="row-sub">Claude Code · Codex · OpenCode · pi · dsh</div>
            </div>
          </div>
          <div className="row">
            <div className="row-main">
              <div className="row-title">{t('about.repository')}</div>
              <div className="row-sub mono">https://github.com/yisuper/0key</div>
            </div>
            <button className="btn ghost" onClick={() => copyText('https://github.com/yisuper/0key')}>
              {t('common.copy')}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}

function VaultGate({
  needsSetup,
  onUnlocked,
}: {
  needsSetup: boolean
  onUnlocked: () => void
}) {
  const { t } = useI18n()
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setErr('')
    if (needsSetup) {
      if (password.length < 6) {
        setErr(t('vault.errTooShort'))
        return
      }
      if (password !== confirm) {
        setErr(t('vault.errMismatch'))
        return
      }
    }
    setBusy(true)
    try {
      if (needsSetup) {
        await api.vaultSetup(password)
      } else {
        await api.vaultUnlock(password)
      }
      setPassword('')
      setConfirm('')
      onUnlocked()
    } catch (error) {
      setErr(error instanceof APIError ? error.message : String(error))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="auth-screen">
      <form className="auth-box" onSubmit={handleSubmit}>
        <h2 style={{ margin: 0 }}><BrandLogo iconSize={24} fontSize={18} /></h2>
        <div style={{ fontWeight: 600, fontSize: 15 }}>
          {needsSetup ? t('vault.setupTitle') : t('vault.unlockTitle')}
        </div>
        <p className="row-sub" style={{ whiteSpace: 'normal', margin: 0 }}>
          {needsSetup ? t('vault.setupDesc') : t('vault.unlockDesc')}
        </p>
        <input
          {...NO_AUTO_CAP}
          className="input"
          type="password"
          placeholder={t('vault.passwordPlaceholder')}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          required
          autoFocus
        />
        {needsSetup && (
          <input
            {...NO_AUTO_CAP}
            className="input"
            type="password"
            placeholder={t('vault.confirmPlaceholder')}
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
            required
          />
        )}
        {err && <div style={{ color: 'var(--danger)', fontSize: 13 }}>{err}</div>}
        <button className="btn primary" type="submit" disabled={busy}>
          {busy
            ? (needsSetup ? t('vault.settingUp') : t('vault.unlocking'))
            : (needsSetup ? t('vault.setupSubmit') : t('vault.unlockSubmit'))}
        </button>
      </form>
    </div>
  )
}
