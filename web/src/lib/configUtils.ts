import { useCallback, useEffect, useMemo, useState } from 'react'
import { useMeta } from '@/App'
import {
  getConfig, updateConfig, ConflictApiError, RateLimitApiError,
  type AccountConfig, type ConfigResponse, type SourceConfig, type TargetConfig,
  type BackupConfig, type ScheduleConfig, type HeartbeatConfig,
  type NotificationsConfig, type ConfigUpdatePayload,
} from '@/lib/api'

// ── Types ──────────────────────────────────────────────────────────────────────

export interface ConfigParts {
  accounts: AccountConfig[]
  sources: SourceConfig[]
  targets: TargetConfig[]
  backup: BackupConfig
  schedule: ScheduleConfig
  heartbeat: HeartbeatConfig
  notifications: NotificationsConfig
}

export interface SaveResult {
  ok: boolean
  error?: string
  conflict?: boolean
}

export interface ConfigStateApi {
  noAuth: boolean
  loading: boolean
  error: string | null
  writable: boolean
  configPath: string
  parts: ConfigParts | null
  payload: Omit<ConfigUpdatePayload, 'secrets'> | null
  saving: boolean
  reload: () => Promise<void>
  commit: (nextParts: ConfigParts, secrets?: Record<string, string>) => Promise<SaveResult>
}

// ── Helpers ────────────────────────────────────────────────────────────────────

export function splitList(raw: string): string[] {
  return raw.split(/[\n,]/).map(x => x.trim()).filter(Boolean)
}

export function uniqueId(base: string, existing: string[]): string {
  const taken = new Set(existing)
  let id = base
  let n = 2
  while (taken.has(id)) id = `${base}-${n++}`
  return id
}

export function isValidId(raw: string): boolean {
  return /^[A-Za-z0-9][A-Za-z0-9_-]*$/.test(raw.trim())
}

export function accountSecret(id: string): string {
  return `account:${id.trim()}`
}

export function sourceSecret(id: string): string {
  return `source:${id.trim()}`
}

export function targetSecret(id: string): string {
  return `target:${id.trim()}`
}

export function targetClientSecret(id: string): string {
  return `target:${id.trim()}:client_secret`
}

const WD_ZH = ['日', '一', '二', '三', '四', '五', '六']
const WD_EN = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

export function formatCronHuman(cron: string, locale: string): string {
  const parts = cron.trim().split(/\s+/)
  if (parts.length !== 5) return cron
  const [m, h, dom, mon, dow] = parts
  const timeOk = /^\d{1,2}$/.test(m) && /^\d{1,2}$/.test(h)
  const time = timeOk ? `${h.padStart(2, '0')}:${m.padStart(2, '0')}` : '?'
  const zh = locale === 'zh'
  if (dom === '*' && mon === '*' && dow === '*') {
    return zh ? `每天 ${time}` : `Daily at ${time}`
  }
  if (/^\*\/\d+$/.test(dom) && mon === '*' && dow === '*') {
    const n = dom.slice(2)
    return zh ? `每 ${n} 天 ${time}` : `Every ${n} days at ${time}`
  }
  if (dom === '*' && mon === '*' && /^\d+$/.test(dow)) {
    const d = Number(dow) % 7
    return zh ? `每周${WD_ZH[d]} ${time}` : `${WD_EN[d]}s at ${time}`
  }
  return cron
}

export function platformLabel(type: string): string {
  switch (type) {
    case 'github': return 'GitHub'
    case 'gitea': return 'Gitea'
    case 'forgejo': return 'Forgejo'
    case 'rclone': return 'rclone'
    default: return type
  }
}

// ── Defaults ───────────────────────────────────────────────────────────────────

export function defaultBackup(): BackupConfig {
  return {
    data_dir: '',
    max_concurrency: 1,
    request_interval: '2s',
    repo_timeout: '15m',
    min_free_disk_mb: 1024,
    skip_unchanged: true,
    force_refresh_every: '168h',
    prune_refs: false,
    orphan_repos: 'archive',
    verify_on_full: true,
    repair_after_failures: 3,
  }
}

export function mkAccountDraft(id: string): AccountConfig {
  return {
    id,
    name: '',
    type: 'github',
    base_url: '',
    token_env: '',
    token_configured: false,
    token_source: 'none',
  }
}

export function mkSourceDraft(id: string): SourceConfig {
  return {
    id,
    name: '',
    account_id: '',
    type: 'github',
    base_url: '',
    token_env: '',
    token_configured: false,
    token_source: 'none',
    affiliation: 'owner',
    orgs: [],
    exclude_orgs: [],
    include: [],
    exclude: [],
    include_forks: true,
    include_archived: true,
    include_wikis: false,
    include_gists: false,
    include_starred: false,
    include_lfs: false,
    targets: [],
  }
}

export function mkTargetDraft(id: string, type = 'rclone'): TargetConfig {
  const isGit = type === 'github' || type === 'gitea' || type === 'forgejo' || type === 'gitlab'
  const isRclone = type === 'rclone'
  return {
    id,
    name: '',
    type,
    mode: isGit ? '' : 'copy',
    remote: '',
    backup_dir: '',
    extra_flags: [],
    base_url: type === 'gitlab' ? 'https://gitlab.com' : '',
    token_env: '',
    token_configured: false,
    token_source: 'none',
    target_owner: '',
    visibility: isGit ? 'private' : '',
    remote_path: isGit || isRclone ? '' : '/octobackup',
    endpoint: '',
    bucket: '',
    region: '',
    access_key: '',
    username: '',
    oauth_account: '',
    oauth_client_id: '',
    client_secret_configured: false,
    timeout: '30m',
  }
}

// ── Normalization (enforces strict backend cross-type rules) ───────────────────

export function normalizeAccount(a: AccountConfig): AccountConfig {
  const isGitHub = a.type === 'github'
  return {
    id: a.id.trim(),
    name: (a.name ?? '').trim(),
    type: a.type,
    base_url: isGitHub ? '' : (a.base_url ?? '').trim(),
    token_env: (a.token_env ?? '').trim(),
    token_configured: Boolean(a.token_configured),
    token_source: a.token_source ?? 'none',
  }
}

export function normalizeSource(s: SourceConfig): SourceConfig {
  const isGitHub = s.type === 'github'
  return {
    id: s.id.trim(),
    name: (s.name ?? '').trim(),
    account_id: (s.account_id ?? '').trim(),
    type: s.type,
    base_url: isGitHub ? '' : (s.base_url ?? '').trim(),
    token_env: (s.token_env ?? '').trim(),
    token_configured: s.token_configured,
    token_source: s.token_source,
    affiliation: isGitHub ? (s.affiliation.trim() || 'owner') : '',
    orgs: splitList(s.orgs.join(',')),
    exclude_orgs: splitList(s.exclude_orgs.join(',')),
    include: s.include.map(x => x.trim()).filter(Boolean),
    exclude: s.exclude.map(x => x.trim()).filter(Boolean),
    include_forks: s.include_forks,
    include_archived: s.include_archived,
    include_wikis: s.include_wikis,
    include_gists: isGitHub ? s.include_gists : false,
    include_starred: isGitHub ? s.include_starred : false,
    include_lfs: s.include_lfs,
    targets: s.targets.map(x => x.trim()).filter(Boolean),
  }
}

export function normalizeTarget(tg: TargetConfig): TargetConfig {
  const type = tg.type.trim()
  const isRclone = type === 'rclone'
  const isGit = type === 'github' || type === 'gitea' || type === 'forgejo' || type === 'gitlab'
  const isS3 = type === 's3'
  const isWebDAV = type === 'webdav'
  const isOAuth = type === 'gdrive' || type === 'onedrive' || type === 'dropbox' || type === 'aliyundrive'
  const isStorage = isRclone || isS3 || isWebDAV || isOAuth

  return {
    id: tg.id.trim(),
    name: (tg.name ?? '').trim(),
    type,
    mode: isStorage ? ((tg.mode ?? '').trim() || 'copy') : '',
    remote: isRclone ? (tg.remote ?? '').trim() : '',
    backup_dir: isStorage ? (tg.backup_dir ?? '').trim() : '',
    extra_flags: isStorage ? (tg.extra_flags ?? []).map(x => x.trim()).filter(Boolean) : [],
    base_url: (type === 'gitea' || type === 'forgejo' || type === 'gitlab' || isWebDAV)
      ? (tg.base_url ?? '').trim()
      : '',
    token_env: isRclone ? '' : (tg.token_env ?? '').trim(),
    token_configured: Boolean(tg.token_configured),
    token_source: tg.token_source ?? 'none',
    target_owner: isGit ? (tg.target_owner ?? '').trim() : '',
    visibility: isGit ? (tg.visibility === 'private' ? 'private' : 'source') : '',
    remote_path: (isS3 || isWebDAV || isOAuth) ? (tg.remote_path ?? '').trim() : '',
    endpoint: isS3 ? (tg.endpoint ?? '').trim() : '',
    bucket: isS3 ? (tg.bucket ?? '').trim() : '',
    region: isS3 ? (tg.region ?? '').trim() : '',
    access_key: isS3 ? (tg.access_key ?? '').trim() : '',
    username: isWebDAV ? (tg.username ?? '').trim() : '',
    oauth_account: isOAuth ? (tg.oauth_account ?? '').trim() : '',
    oauth_client_id: isOAuth ? (tg.oauth_client_id ?? '').trim() : '',
    client_secret_configured: Boolean(tg.client_secret_configured),
    timeout: (tg.timeout ?? '').trim() || '30m',
  }
}

export function normalizeBackup(b: BackupConfig): BackupConfig {
  return {
    ...b,
    max_concurrency: Math.min(5, Math.max(1, Number(b.max_concurrency) || 1)),
    request_interval: b.request_interval.trim() || '2s',
    repo_timeout: b.repo_timeout.trim() || '15m',
    force_refresh_every: b.force_refresh_every.trim() || '168h',
    orphan_repos: b.orphan_repos === 'keep' ? 'keep' : 'archive',
    min_free_disk_mb: Math.max(0, Number(b.min_free_disk_mb) || 0),
    repair_after_failures: Math.max(0, Number(b.repair_after_failures) || 0),
  }
}

export function partsFromConfig(cfg: ConfigResponse): ConfigParts {
  return {
    accounts: (cfg.accounts ?? []).map(a => ({
      ...a,
      name: a.name ?? '',
      base_url: a.base_url ?? '',
      token_env: a.token_env ?? '',
    })),
    sources: (cfg.sources ?? []).map(s => ({
      ...s,
      name: s.name ?? '',
      account_id: s.account_id ?? '',
      orgs: s.orgs ?? [],
      exclude_orgs: s.exclude_orgs ?? [],
      include: s.include ?? [],
      exclude: s.exclude ?? [],
      targets: s.targets ?? [],
    })),
    targets: cfg.targets.map(tg => ({
      ...tg,
      name: tg.name ?? '',
      extra_flags: tg.extra_flags ?? [],
      remote_path: tg.remote_path ?? '',
      endpoint: tg.endpoint ?? '',
      bucket: tg.bucket ?? '',
      region: tg.region ?? '',
      access_key: tg.access_key ?? '',
      username: tg.username ?? '',
      oauth_account: tg.oauth_account ?? '',
      oauth_client_id: tg.oauth_client_id ?? '',
      client_secret_configured: Boolean(tg.client_secret_configured),
    })),
    backup: { ...cfg.backup },
    schedule: { ...cfg.schedule },
    heartbeat: { ...cfg.heartbeat },
    notifications: { webhook: { ...cfg.notifications.webhook } },
  }
}

export function payloadFromParts(p: ConfigParts): Omit<ConfigUpdatePayload, 'secrets'> {
  return {
    accounts: p.accounts.map(normalizeAccount),
    sources: p.sources.map(normalizeSource),
    targets: p.targets.map(normalizeTarget),
    backup: normalizeBackup(p.backup),
    schedule: { ...p.schedule, cron: p.schedule.cron.trim() },
    heartbeat: { url: p.heartbeat.url.trim(), failure_url: p.heartbeat.failure_url.trim() },
    notifications: {
      webhook: {
        enabled: p.notifications.webhook.enabled,
        url: p.notifications.webhook.url.trim(),
        on_failure_only: p.notifications.webhook.on_failure_only,
      },
    },
  }
}

// ── useConfigState hook ────────────────────────────────────────────────────────

export function useConfigState(): ConfigStateApi {
  const { meta } = useMeta()
  const noAuth = !meta?.auth_required

  const [loading, setLoading] = useState(!noAuth)
  const [error, setError] = useState<string | null>(null)
  const [writable, setWritable] = useState(true)
  const [configPath, setConfigPath] = useState('')
  const [parts, setParts] = useState<ConfigParts | null>(null)
  const [saving, setSaving] = useState(false)

  const applyConfig = useCallback((cfg: ConfigResponse) => {
    setWritable(cfg.writable)
    setConfigPath(cfg.config_path)
    setParts(partsFromConfig(cfg))
  }, [])

  const reload = useCallback(async () => {
    if (noAuth) {
      setLoading(false)
      return
    }
    setLoading(true)
    setError(null)
    try {
      applyConfig(await getConfig())
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load configuration')
    } finally {
      setLoading(false)
    }
  }, [noAuth, applyConfig])

  useEffect(() => {
    void reload()
  }, [reload])

  const payload = useMemo(
    () => (parts ? payloadFromParts(parts) : null),
    [parts],
  )

  const commit = useCallback(async (
    nextParts: ConfigParts,
    secrets?: Record<string, string>,
  ): Promise<SaveResult> => {
    setSaving(true)
    const cleanSecrets: Record<string, string> = {}
    if (secrets) {
      for (const [k, v] of Object.entries(secrets)) {
        if (v.trim()) cleanSecrets[k] = v.trim()
      }
    }
    try {
      const nextPayload = payloadFromParts(nextParts)
      const cfg = await updateConfig({
        ...nextPayload,
        ...(Object.keys(cleanSecrets).length > 0 ? { secrets: cleanSecrets } : {}),
      })
      applyConfig(cfg)
      return { ok: true }
    } catch (e) {
      if (e instanceof ConflictApiError) {
        return { ok: false, error: e.message, conflict: true }
      }
      if (e instanceof RateLimitApiError) {
        return { ok: false, error: e.message }
      }
      return { ok: false, error: e instanceof Error ? e.message : 'Save failed' }
    } finally {
      setSaving(false)
    }
  }, [applyConfig])

  return {
    noAuth,
    loading,
    error,
    writable,
    configPath,
    parts,
    payload,
    saving,
    reload,
    commit,
  }
}
