import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import {
  AlertCircle, ArrowLeft, Check, CheckCircle2, Cloud, Copy, ExternalLink,
  Eye, EyeOff, Info, Loader2, MoreHorizontal, Pencil,
  PlugZap, Plus, Search, ShieldCheck, Terminal, Trash2,
} from 'lucide-react'
import {
  exchangeOAuthCode, getOAuthProviders, getStatus, probeTarget, revealConfigSecret, startOAuth,
  type StatusResponse, type TargetConfig, type TargetProbeRequest, type TargetSummary,
} from '@/lib/api'
import { useI18n, interpolate } from '@/lib/i18n'
import { formatDateShort } from '@/lib/utils'
import {
  useConfigState, isValidId, mkTargetDraft, targetClientSecret, targetSecret,
} from '@/lib/configUtils'
import {
  TARGET_PROVIDERS, getProviderMeta, providerLabel, slugifyTargetId, summarizeTargetLocation,
  type TargetCategory, type TargetProviderId,
} from '@/lib/targetProviders'
import { TargetProviderIcon } from '@/components/TargetProviderIcon'
import { YamlExportButton } from '@/components/YamlExportSheet'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select'
import {
  Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem,
  DropdownMenuSeparator, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip, TooltipContent, TooltipProvider, TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  Accordion, AccordionContent, AccordionItem, AccordionTrigger,
} from '@/components/ui/accordion'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '@/components/ui/alert-dialog'

interface TargetRow {
  id: string
  name: string
  provider: TargetProviderId
  category: TargetCategory
  subtitle: string
  linkedTaskCount: number
  summary?: TargetSummary
  raw: TargetConfig
}

interface ProbeState {
  status: 'idle' | 'testing' | 'ok' | 'error'
  message?: string
}

interface TargetFormState {
  id: string
  name: string
  provider: TargetProviderId
  // Git
  base_url: string
  target_owner: string
  visibility: 'source' | 'private'
  // Storage / rclone
  mode: 'copy' | 'sync'
  remote: string
  backup_dir: string
  extra_flags_raw: string
  timeout: string
  remote_path: string
  // OAuth
  oauth_connected: boolean
  oauth_account: string
  oauth_token_ref: string
  oauth_manual_token: string
  oauth_client_id: string
  oauth_client_secret: string
  oauth_redirect_uri: string
  oauth_pending_state: string
  oauth_code_input: string
  client_secret_configured: boolean
  // S3
  endpoint: string
  bucket: string
  region: string
  access_key: string
  // WebDAV
  webdav_url: string
  webdav_user: string
  // Secret field (PAT / S3 secret / WebDAV pass)
  secret: string
  secret_configured: boolean
  token_env: string
}

const MASK_SENTINEL = '••••••••••••••••••••••••'
const QUICK_START_IDS: TargetProviderId[] = ['github', 'gdrive', 'onedrive', 's3', 'gitea', 'webdav']

interface OAuthGuideSpec {
  consoleUrl: string
  rcloneCommand: string
  stepsZh: string[]
  stepsEn: string[]
}

const OAUTH_GUIDES: Partial<Record<TargetProviderId, OAuthGuideSpec>> = {
  gdrive: {
    consoleUrl: 'https://console.cloud.google.com/apis/credentials',
    rcloneCommand: 'rclone authorize "drive"',
    stepsZh: [
      '打开 Google Cloud 控制台，新建项目并启用「Google Drive API」',
      '创建 OAuth 客户端 ID（Web 应用），将下方回调地址加入「已获授权的重定向 URI」',
      '复制生成的 Client ID 与 Client Secret 填入下方，点击「去官方授权」即可完成绑定',
    ],
    stepsEn: [
      'Open Google Cloud Console, create a project and enable "Google Drive API"',
      'Create an OAuth Client ID (Web application) and add the Redirect URI below to Authorized redirect URIs',
      'Paste the Client ID & Client Secret below and click Authorize',
    ],
  },
  onedrive: {
    consoleUrl: 'https://portal.azure.com/#blade/Microsoft_AAD_RegisteredApps/ApplicationsListBlade',
    rcloneCommand: 'rclone authorize "onedrive"',
    stepsZh: [
      '打开 Microsoft Azure 应用注册 → 新注册；「受支持的账户类型」务必选「任何 Entra ID 租户 + 个人 Microsoft 帐户」（不要选单租户或仅限个人），重定向 URI 选 Web 并填入下方地址',
      '进入「证书和密码」→ 新建客户端密码，复制「值 (Value)」列（不要复制「机密 ID」）作为 Client Secret；在「API 权限」添加 Microsoft Graph 委托权限 Files.ReadWrite 与 offline_access',
      '复制概览页的「应用程序 (客户端) ID」作为 Client ID 填入下方，点击「去官方授权」',
    ],
    stepsEn: [
      'Open Azure App Registrations → New registration; select "Accounts in any organizational directory and personal Microsoft accounts" (do NOT pick single-tenant or personal-only), and add the Web Redirect URI below',
      'Under Certificates & secrets, create a client secret and copy the "Value" column (NOT Secret ID); under API permissions add delegated Files.ReadWrite and offline_access',
      'Copy Application (client) ID into Client ID below and click Authorize',
    ],
  },
  dropbox: {
    consoleUrl: 'https://www.dropbox.com/developers/apps',
    rcloneCommand: 'rclone authorize "dropbox"',
    stepsZh: [
      '打开 Dropbox App Console，创建 Scoped access 应用并勾选 files.content.write / read 权限',
      '在 Settings 的 OAuth 2 Redirect URIs 中添加下方回调地址',
      '复制 App key (Client ID) 与 App secret (Client Secret) 填入下方，点击「去官方授权」',
    ],
    stepsEn: [
      'Open Dropbox App Console, create a Scoped access app with files.content.write / read permissions',
      'Add the Redirect URI below under OAuth 2 Redirect URIs in Settings',
      'Paste App key (Client ID) & App secret (Client Secret) below and click Authorize',
    ],
  },
  aliyundrive: {
    consoleUrl: 'https://www.alipan.com/',
    rcloneCommand: 'rclone authorize "aliyundrive"',
    stepsZh: [
      '若使用自建 AList + WebDAV（推荐），直接点击上方「切换为 WebDAV 配置」即可',
      '如已具备阿里云盘开放平台企业应用凭据，可填入下方 Client ID / Secret 或粘贴 refresh_token',
    ],
    stepsEn: [
      'For AList + WebDAV (recommended), click "Switch to WebDAV" above',
      'If you hold verified Aliyun Drive Open Platform credentials, enter Client ID / Secret or paste a refresh token below',
    ],
  },
}

function defaultOAuthRedirectUri(): string {
  if (typeof window !== 'undefined' && window.location?.origin) {
    const { protocol, hostname, port } = window.location
    if (protocol === 'https:') {
      return `${window.location.origin}/api/v1/oauth/callback`
    }
    // Azure/Google Web OAuth rejects http://127.0.0.1 and raw LAN IPs; http://localhost:<port> is accepted.
    const portSuffix = port ? `:${port}` : ''
    if (hostname === 'localhost' || hostname === '127.0.0.1' || hostname === '[::1]') {
      return `http://localhost${portSuffix}/api/v1/oauth/callback`
    }
    return `http://localhost${portSuffix || ':8080'}/api/v1/oauth/callback`
  }
  return 'http://localhost:8080/api/v1/oauth/callback'
}

function emptyForm(provider: TargetProviderId): TargetFormState {
  return {
    id: '',
    name: '',
    provider,
    base_url: provider === 'gitlab' ? 'https://gitlab.com' : '',
    target_owner: '',
    visibility: 'private',
    mode: 'copy',
    remote: '',
    backup_dir: '',
    extra_flags_raw: '',
    timeout: '30m',
    remote_path: '/octobackup',
    oauth_connected: false,
    oauth_account: '',
    oauth_token_ref: '',
    oauth_manual_token: '',
    oauth_client_id: '',
    oauth_client_secret: '',
    oauth_redirect_uri: defaultOAuthRedirectUri(),
    oauth_pending_state: '',
    oauth_code_input: '',
    client_secret_configured: false,
    endpoint: '',
    bucket: '',
    region: '',
    access_key: '',
    webdav_url: '',
    webdav_user: '',
    secret: '',
    secret_configured: false,
    token_env: '',
  }
}

function formFromTarget(tg: TargetConfig): TargetFormState {
  const provider = getProviderMeta(tg.type).id
  return {
    id: tg.id,
    name: tg.name || tg.id,
    provider,
    base_url: provider === 'webdav' ? '' : (tg.base_url || (provider === 'gitlab' ? 'https://gitlab.com' : '')),
    target_owner: tg.target_owner || '',
    visibility: tg.visibility === 'source' ? 'source' : 'private',
    mode: tg.mode === 'sync' ? 'sync' : 'copy',
    remote: tg.remote || '',
    backup_dir: tg.backup_dir || '',
    extra_flags_raw: (tg.extra_flags ?? []).join('\n'),
    timeout: tg.timeout || '30m',
    remote_path: tg.remote_path || '/octobackup',
    oauth_connected: Boolean(tg.token_configured),
    oauth_account: tg.oauth_account || '',
    oauth_token_ref: '',
    oauth_manual_token: '',
    oauth_client_id: tg.oauth_client_id || '',
    oauth_client_secret: '',
    oauth_redirect_uri: defaultOAuthRedirectUri(),
    oauth_pending_state: '',
    oauth_code_input: '',
    client_secret_configured: Boolean(tg.client_secret_configured),
    endpoint: tg.endpoint || '',
    bucket: tg.bucket || '',
    region: tg.region || '',
    access_key: tg.access_key || '',
    webdav_url: provider === 'webdav' ? (tg.base_url || '') : '',
    webdav_user: tg.username || '',
    secret: '',
    secret_configured: Boolean(tg.token_configured),
    token_env: tg.token_env || '',
  }
}

export default function Targets() {
  const { t, locale } = useI18n()
  const navigate = useNavigate()
  const {
    noAuth, loading, error, writable, parts, payload, saving, reload, commit,
  } = useConfigState()

  const [targetStats, setTargetStats] = useState<Record<string, TargetSummary>>({})
  const [oauthConfigured, setOauthConfigured] = useState<Record<string, boolean>>({})
  const [rowProbes, setRowProbes] = useState<Record<string, ProbeState>>({})
  const [banner, setBanner] = useState<{ kind: 'success' | 'error'; text: string } | null>(null)
  const [failureDetail, setFailureDetail] = useState<{ target: string; error: string; time?: string } | null>(null)

  // Filters
  const [search, setSearch] = useState('')
  const [catFilter, setCatFilter] = useState<'all' | TargetCategory>('all')

  // Create / Edit dialog state
  const [dialogOpen, setDialogOpen] = useState(false)
  const [dialogStep, setDialogStep] = useState<'pick' | 'form'>('pick')
  const [editingRow, setEditingRow] = useState<TargetRow | null>(null)
  const [form, setForm] = useState<TargetFormState>(() => emptyForm('github'))
  const [secretDirty, setSecretDirty] = useState(false)
  const [secretLoaded, setSecretLoaded] = useState(false)
  const [revealingSecret, setRevealingSecret] = useState(false)
  const [showSecret, setShowSecret] = useState(false)
  const [oauthBusy, setOauthBusy] = useState(false)
  const [oauthExchanging, setOauthExchanging] = useState(false)
  const [oauthTab, setOauthTab] = useState<'guide' | 'rclone'>('guide')
  const [copiedSnippet, setCopiedSnippet] = useState<string | null>(null)
  const [dialogProbe, setDialogProbe] = useState<ProbeState>({ status: 'idle' })
  const [dialogErr, setDialogErr] = useState<string | null>(null)

  // Delete dialog
  const [deleteRow, setDeleteRow] = useState<TargetRow | null>(null)

  // Tracked timers for clean teardown
  const bannerTimerRef = useRef<number | null>(null)
  const copyTimerRef = useRef<number | null>(null)

  useEffect(() => {
    return () => {
      if (bannerTimerRef.current !== null) {
        window.clearTimeout(bannerTimerRef.current)
        bannerTimerRef.current = null
      }
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
        copyTimerRef.current = null
      }
    }
  }, [])

  const loadEnrichment = useCallback(async () => {
    if (noAuth) return
    try {
      const s = await getStatus() as StatusResponse
      if ('targets' in s && Array.isArray(s.targets)) {
        const map: Record<string, TargetSummary> = {}
        for (const item of s.targets) {
          map[item.id] = item
        }
        setTargetStats(map)
      }
    } catch { /* non-fatal */ }
    try {
      const o = await getOAuthProviders()
      const next: Record<string, boolean> = {}
      for (const [k, v] of Object.entries(o.providers ?? {})) {
        next[k] = Boolean(v?.configured)
      }
      setOauthConfigured(next)
    } catch { /* non-fatal */ }
  }, [noAuth])

  useEffect(() => {
    void loadEnrichment()
  }, [loadEnrichment])

  function showBanner(kind: 'success' | 'error', text: string) {
    if (bannerTimerRef.current !== null) {
      window.clearTimeout(bannerTimerRef.current)
      bannerTimerRef.current = null
    }
    setBanner({ kind, text })
    if (kind === 'success') {
      bannerTimerRef.current = window.setTimeout(() => {
        bannerTimerRef.current = null
        setBanner(prev => (prev?.text === text ? null : prev))
      }, 6000)
    }
  }

  const rows: TargetRow[] = useMemo(() => {
    const sources = parts?.sources ?? []
    return (parts?.targets ?? []).map(tg => {
      const meta = getProviderMeta(tg.type)
      const linked = sources.filter(s => s.targets.includes(tg.id)).length
      return {
        id: tg.id,
        name: tg.name || tg.id,
        provider: meta.id,
        category: meta.category,
        subtitle: summarizeTargetLocation(tg),
        linkedTaskCount: linked,
        summary: targetStats[tg.id],
        raw: tg,
      }
    })
  }, [parts, targetStats])

  const filteredRows = useMemo(() => {
    const q = search.trim().toLowerCase()
    return rows.filter(r => {
      if (catFilter !== 'all' && r.category !== catFilter) return false
      if (!q) return true
      return (
        r.name.toLowerCase().includes(q) ||
        r.id.toLowerCase().includes(q) ||
        r.subtitle.toLowerCase().includes(q) ||
        providerLabel(r.provider, locale).toLowerCase().includes(q)
      )
    })
  }, [rows, catFilter, search, locale])

  // ── Dialog open / close helpers ──────────────────────────────────────────────

  function closeDialog() {
    setOauthBusy(false)
    setDialogOpen(false)
  }

  function resetFormTransient() {
    setSecretDirty(false)
    setSecretLoaded(false)
    setRevealingSecret(false)
    setShowSecret(false)
    setOauthBusy(false)
    setOauthExchanging(false)
    setOauthTab('guide')
    setCopiedSnippet(null)
    setDialogProbe({ status: 'idle' })
    setDialogErr(null)
  }

  async function copyHelperText(key: string, text: string) {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedSnippet(key)
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null
        setCopiedSnippet(null)
      }, 2000)
    } catch { /* ignore */ }
  }

  function openCreatePicker() {
    setEditingRow(null)
    setDialogStep('pick')
    resetFormTransient()
    setDialogOpen(true)
  }

  function openCreateForProvider(provider: TargetProviderId) {
    setEditingRow(null)
    setForm(emptyForm(provider))
    setDialogStep('form')
    resetFormTransient()
    setDialogOpen(true)
  }

  function openEdit(row: TargetRow) {
    setEditingRow(row)
    setForm(formFromTarget(row.raw))
    setDialogStep('form')
    resetFormTransient()
    setDialogOpen(true)
  }

  // ── Secret reveal (Eye / EyeOff) ─────────────────────────────────────────────

  const isMaskedPlaceholder =
    Boolean(editingRow && form.secret_configured && !secretDirty && !secretLoaded)

  async function toggleSecretVisibility() {
    if (showSecret) {
      setShowSecret(false)
      return
    }
    if (isMaskedPlaceholder && editingRow) {
      setRevealingSecret(true)
      setDialogErr(null)
      try {
        const res = await revealConfigSecret('target', editingRow.id)
        setForm(prev => ({ ...prev, secret: res.token }))
        setSecretLoaded(true)
        setShowSecret(true)
      } catch (e) {
        setDialogErr(e instanceof Error ? e.message : t.accounts.revealFailed)
      } finally {
        setRevealingSecret(false)
      }
      return
    }
    setShowSecret(true)
  }

  // ── Manual 1Panel-Style 3-Step OAuth Authorization (User Copies Callback URL / Code) ─

  async function handleStartOAuth() {
    setDialogErr(null)
    const hasSavedSecret = Boolean(editingRow && form.client_secret_configured)
    if (!providerServerOAuthReady && (!form.oauth_client_id.trim() || (!form.oauth_client_secret.trim() && !hasSavedSecret))) {
      setDialogErr(t.targets.oauthCredsRequired)
      return
    }
    setOauthBusy(true)
    try {
      const redirectUri = form.oauth_redirect_uri.trim() || defaultOAuthRedirectUri()
      const startRes = await startOAuth({
        target_id: editingRow?.id || undefined,
        provider: form.provider,
        client_id: form.oauth_client_id.trim() || undefined,
        client_secret: form.oauth_client_secret.trim() || undefined,
        redirect_uri: redirectUri,
        manual: true,
      })
      setForm(prev => ({ ...prev, oauth_pending_state: startRes.state }))

      const opened = window.open(startRes.authorize_url, '_blank', 'noopener,noreferrer')
      if (!opened) {
        setDialogErr(t.targets.oauthPopupBlocked)
      }
    } catch (e) {
      setDialogErr(e instanceof Error ? e.message : t.common.error)
    } finally {
      setOauthBusy(false)
    }
  }

  async function handleExchangeOAuthCode() {
    const rawCode = form.oauth_code_input.trim()
    if (!rawCode) {
      setDialogErr(t.targets.oauthCodeRequired)
      return
    }
    setDialogErr(null)
    setOauthExchanging(true)
    try {
      const res = await exchangeOAuthCode({
        target_id: editingRow?.id || undefined,
        provider: form.provider,
        state: form.oauth_pending_state || undefined,
        code: rawCode,
        client_id: form.oauth_client_id.trim() || undefined,
        client_secret: form.oauth_client_secret.trim() || undefined,
        redirect_uri: form.oauth_redirect_uri.trim() || defaultOAuthRedirectUri(),
      })
      setForm(prev => ({
        ...prev,
        oauth_connected: true,
        oauth_token_ref: res.token_ref,
        oauth_account: res.account || prev.oauth_account || providerLabel(prev.provider, locale),
        oauth_manual_token: '',
        oauth_pending_state: '',
      }))
    } catch (e) {
      setDialogErr(e instanceof Error ? e.message : t.common.error)
    } finally {
      setOauthExchanging(false)
    }
  }

  // ── Real Backend Connection Probing ──────────────────────────────────────────

  function buildProbeRequestFromRow(row: TargetRow): TargetProbeRequest {
    const tg = row.raw
    return {
      id: tg.id,
      type: tg.type,
      base_url: tg.base_url || undefined,
      target_owner: tg.target_owner || undefined,
      visibility: tg.visibility || undefined,
      token_env: tg.token_env || undefined,
      mode: tg.mode || undefined,
      remote: tg.remote || undefined,
      backup_dir: tg.backup_dir || undefined,
      extra_flags: tg.extra_flags,
      remote_path: tg.remote_path || undefined,
      endpoint: tg.endpoint || undefined,
      bucket: tg.bucket || undefined,
      region: tg.region || undefined,
      access_key: tg.access_key || undefined,
      username: tg.username || undefined,
      oauth_client_id: tg.oauth_client_id || undefined,
    }
  }

  function buildProbeRequestFromForm(): TargetProbeRequest {
    const meta = getProviderMeta(form.provider)
    let token: string | undefined
    if (meta.authKind === 'oauth') {
      if (form.oauth_token_ref) {
        token = `oauth_ref:${form.oauth_token_ref}`
      } else if (form.oauth_manual_token.trim()) {
        token = form.oauth_manual_token.trim()
      }
    } else if (meta.authKind !== 'rclone') {
      if (secretDirty && form.secret.trim()) {
        token = form.secret.trim()
      } else if (!editingRow && form.secret.trim()) {
        token = form.secret.trim()
      }
    }
    const extraFlags = form.extra_flags_raw
      .split('\n')
      .map(x => x.trim())
      .filter(Boolean)

    return {
      id: editingRow?.id || undefined,
      type: form.provider,
      base_url: form.provider === 'webdav'
        ? form.webdav_url.trim()
        : (form.provider === 'gitea' || form.provider === 'forgejo' || form.provider === 'gitlab')
          ? form.base_url.trim()
          : undefined,
      target_owner: meta.authKind === 'token' ? (form.target_owner.trim() || undefined) : undefined,
      visibility: meta.authKind === 'token' ? form.visibility : undefined,
      token_env: form.token_env.trim() || undefined,
      token,
      client_secret: form.oauth_client_secret.trim() || undefined,
      mode: meta.authKind !== 'token' ? form.mode : undefined,
      remote: form.provider === 'rclone' ? form.remote.trim() : undefined,
      backup_dir: meta.authKind !== 'token' ? (form.backup_dir.trim() || undefined) : undefined,
      extra_flags: extraFlags.length > 0 ? extraFlags : undefined,
      remote_path: (meta.authKind === 'oauth' || meta.authKind === 's3' || meta.authKind === 'webdav')
        ? (form.remote_path.trim() || undefined)
        : undefined,
      endpoint: form.provider === 's3' ? (form.endpoint.trim() || undefined) : undefined,
      bucket: form.provider === 's3' ? (form.bucket.trim() || undefined) : undefined,
      region: form.provider === 's3' ? (form.region.trim() || undefined) : undefined,
      access_key: form.provider === 's3' ? (form.access_key.trim() || undefined) : undefined,
      username: form.provider === 'webdav' ? (form.webdav_user.trim() || undefined) : undefined,
      oauth_client_id: meta.authKind === 'oauth' ? (form.oauth_client_id.trim() || undefined) : undefined,
    }
  }

  function formatProbeSuccess(
    provider: TargetProviderId,
    opts: { account?: string; path?: string; bucket?: string; remote?: string },
  ): string {
    const meta = getProviderMeta(provider)
    const pLabel = providerLabel(provider, locale)
    const acct = opts.account?.trim()
    const acctSuffix = acct ? (locale === 'zh' ? `（${acct}）` : ` (${acct})`) : ''
    if (meta.authKind === 'oauth') {
      return interpolate(t.targets.testSuccessCloud, {
        provider: pLabel,
        account: acctSuffix,
        path: opts.path?.trim() || '/octobackup',
      })
    }
    if (meta.authKind === 'token') {
      return interpolate(t.targets.testSuccessGit, {
        provider: pLabel,
        account: acctSuffix,
      })
    }
    if (meta.authKind === 's3') {
      return interpolate(t.targets.testSuccessS3, {
        provider: pLabel,
        bucket: opts.bucket?.trim() || '-',
      })
    }
    if (meta.authKind === 'webdav') {
      return t.targets.testSuccessWebdav
    }
    return interpolate(t.targets.testSuccessRclone, {
      remote: opts.remote?.trim() || '-',
    })
  }

  async function runRowTest(row: TargetRow) {
    setRowProbes(prev => ({ ...prev, [row.id]: { status: 'testing' } }))
    try {
      const res = await probeTarget(buildProbeRequestFromRow(row))
      const msg = formatProbeSuccess(row.provider, {
        account: res.account || row.raw.oauth_account,
        path: row.raw.remote_path,
        bucket: row.raw.bucket,
        remote: row.raw.remote,
      })
      setRowProbes(prev => ({ ...prev, [row.id]: { status: 'ok', message: msg } }))
    } catch (e) {
      setRowProbes(prev => ({
        ...prev,
        [row.id]: { status: 'error', message: e instanceof Error ? e.message : t.common.error },
      }))
    }
  }

  async function runDialogTest() {
    const err = validateForm()
    if (err) {
      setDialogErr(err)
      return
    }
    setDialogErr(null)
    setDialogProbe({ status: 'testing' })
    try {
      const res = await probeTarget(buildProbeRequestFromForm())
      const msg = formatProbeSuccess(form.provider, {
        account: res.account || form.oauth_account,
        path: form.remote_path,
        bucket: form.bucket,
        remote: form.remote,
      })
      setDialogProbe({ status: 'ok', message: msg })
    } catch (e) {
      setDialogProbe({ status: 'error', message: e instanceof Error ? e.message : t.common.error })
    }
  }

  // ── Form Validation & Save ───────────────────────────────────────────────────

  function validateForm(): string | null {
    const meta = getProviderMeta(form.provider)
    const name = form.name.trim()
    if (!name) return t.targets.targetNameRequired

    if (meta.authKind === 'rclone') {
      if (!form.remote.trim()) return t.targets.remoteRequired
      if (form.mode === 'sync' && !form.backup_dir.trim()) return t.targets.backupDirRequired
    } else if (meta.authKind === 'token') {
      if ((form.provider === 'gitea' || form.provider === 'forgejo') && !form.base_url.trim()) {
        return t.targets.urlRequired
      }
      const hasSecret = Boolean(form.secret.trim()) || (Boolean(editingRow) && form.secret_configured && !secretDirty)
      if (!hasSecret) return t.targets.tokenRequired
    } else if (meta.authKind === 'oauth') {
      const hasOAuth =
        Boolean(form.oauth_token_ref) ||
        Boolean(form.oauth_manual_token.trim()) ||
        (Boolean(editingRow) && form.secret_configured)
      if (!hasOAuth) return t.targets.oauthRequired
      if (form.mode === 'sync' && !form.backup_dir.trim()) return t.targets.backupDirRequired
    } else if (meta.authKind === 's3') {
      if (!form.bucket.trim() || !form.access_key.trim()) return t.targets.s3Required
      const hasSecret = Boolean(form.secret.trim()) || (Boolean(editingRow) && form.secret_configured && !secretDirty)
      if (!hasSecret) return t.targets.tokenRequired
      if (form.mode === 'sync' && !form.backup_dir.trim()) return t.targets.backupDirRequired
    } else if (meta.authKind === 'webdav') {
      if (!form.webdav_url.trim() || !form.webdav_user.trim()) return t.targets.webdavRequired
      const hasSecret = Boolean(form.secret.trim()) || (Boolean(editingRow) && form.secret_configured && !secretDirty)
      if (!hasSecret) return t.targets.tokenRequired
      if (form.mode === 'sync' && !form.backup_dir.trim()) return t.targets.backupDirRequired
    }
    return null
  }

  async function handleSave() {
    if (!parts) return
    const validationErr = validateForm()
    if (validationErr) {
      setDialogErr(validationErr)
      return
    }
    setDialogErr(null)

    const meta = getProviderMeta(form.provider)
    const existingIds = parts.targets.map(tg => tg.id)
    const id = editingRow
      ? editingRow.id
      : (form.id.trim() || slugifyTargetId(form.name, meta.defaultIdPrefix, existingIds))

    if (!isValidId(id)) {
      setDialogErr(t.targets.idInvalid)
      return
    }
    if (!editingRow && existingIds.includes(id)) {
      setDialogErr(t.targets.idDuplicate)
      return
    }

    const base = mkTargetDraft(id, form.provider)
    const extraFlags = form.extra_flags_raw
      .split('\n')
      .map(x => x.trim())
      .filter(Boolean)

    const nextTarget: TargetConfig = {
      ...base,
      id,
      name: form.name.trim(),
      type: form.provider,
      mode: meta.authKind === 'token' ? '' : form.mode,
      remote: form.provider === 'rclone' ? form.remote.trim() : '',
      backup_dir: meta.authKind === 'token' ? '' : form.backup_dir.trim(),
      extra_flags: meta.authKind === 'token' ? [] : extraFlags,
      base_url: form.provider === 'webdav'
        ? form.webdav_url.trim()
        : (form.provider === 'gitea' || form.provider === 'forgejo' || form.provider === 'gitlab')
          ? form.base_url.trim()
          : '',
      token_env: form.token_env.trim(),
      token_configured: form.secret_configured,
      token_source: editingRow?.raw.token_source ?? 'none',
      target_owner: meta.authKind === 'token' ? form.target_owner.trim() : '',
      visibility: meta.authKind === 'token' ? form.visibility : '',
      remote_path: (meta.authKind === 'oauth' || meta.authKind === 's3' || meta.authKind === 'webdav')
        ? form.remote_path.trim()
        : '',
      endpoint: form.provider === 's3' ? form.endpoint.trim() : '',
      bucket: form.provider === 's3' ? form.bucket.trim() : '',
      region: form.provider === 's3' ? form.region.trim() : '',
      access_key: form.provider === 's3' ? form.access_key.trim() : '',
      username: form.provider === 'webdav' ? form.webdav_user.trim() : '',
      oauth_account: meta.authKind === 'oauth' ? form.oauth_account.trim() : '',
      oauth_client_id: meta.authKind === 'oauth' ? form.oauth_client_id.trim() : '',
      client_secret_configured: form.client_secret_configured,
      timeout: form.timeout.trim() || '30m',
    }

    const secrets: Record<string, string> = {}
    if (meta.authKind === 'oauth') {
      if (form.oauth_token_ref) {
        secrets[targetSecret(id)] = `oauth_ref:${form.oauth_token_ref}`
      } else if (form.oauth_manual_token.trim()) {
        secrets[targetSecret(id)] = form.oauth_manual_token.trim()
      }
      if (form.oauth_client_secret.trim()) {
        secrets[targetClientSecret(id)] = form.oauth_client_secret.trim()
      }
    } else if (meta.authKind !== 'rclone') {
      if ((secretDirty || !editingRow) && form.secret.trim()) {
        secrets[targetSecret(id)] = form.secret.trim()
      }
    }

    const nextTargets = editingRow
      ? parts.targets.map(tg => (tg.id === editingRow.id ? nextTarget : tg))
      : [...parts.targets, nextTarget]

    const res = await commit({ ...parts, targets: nextTargets }, secrets)
    if (!res.ok) {
      setDialogErr(res.conflict ? t.common.conflictError : (res.error ?? t.common.error))
      return
    }
    closeDialog()
    showBanner('success', t.common.saved)
    void loadEnrichment()
  }

  async function handleConfirmDelete() {
    if (!deleteRow || !parts) return
    const targetId = deleteRow.id
    setDeleteRow(null)

    const nextTargets = parts.targets.filter(tg => tg.id !== targetId)
    const nextSources = parts.sources.map(s => ({
      ...s,
      targets: s.targets.filter(tid => tid !== targetId),
    }))
    const res = await commit({ ...parts, targets: nextTargets, sources: nextSources })
    if (!res.ok) {
      showBanner('error', res.conflict ? t.common.conflictError : (res.error ?? t.common.error))
      return
    }
    showBanner('success', t.common.saved)
    void loadEnrichment()
  }

  // ── Guards ───────────────────────────────────────────────────────────────────

  if (noAuth) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-bold">{t.targets.title}</h1>
        <Alert variant="warning">
          <Info className="h-4 w-4" />
          <AlertDescription>{t.repos.noAuthAlert}</AlertDescription>
        </Alert>
      </div>
    )
  }

  if (loading) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-10 w-56 rounded-lg" />
        <Skeleton className="h-10 w-full max-w-md rounded-lg" />
        <Skeleton className="h-56 w-full rounded-lg" />
      </div>
    )
  }

  if (error || !parts || !payload) {
    return (
      <Alert variant="destructive">
        <AlertCircle className="h-4 w-4" />
        <AlertTitle>{t.common.error}</AlertTitle>
        <AlertDescription>
          {error}{' '}
          <button type="button" className="underline" onClick={() => void reload()}>{t.common.retry}</button>
        </AlertDescription>
      </Alert>
    )
  }

  const activeMeta = getProviderMeta(form.provider)
  const providerServerOAuthReady = Boolean(oauthConfigured[form.provider])
  const hasSavedClientSecret = Boolean(editingRow && form.client_secret_configured)
  const canStartBrowserOAuth =
    providerServerOAuthReady ||
    (Boolean(form.oauth_client_id.trim()) && (Boolean(form.oauth_client_secret.trim()) || hasSavedClientSecret))

  const categoryLabels: { key: 'all' | TargetCategory; label: string }[] = [
    { key: 'all', label: t.targets.catAll },
    { key: 'git', label: t.targets.catGit },
    { key: 'cloud', label: t.targets.catCloud },
    { key: 'storage', label: t.targets.catStorage },
  ]

  return (
    <TooltipProvider delayDuration={180}>
      <div className="space-y-6">
        {/* Header */}
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h1 className="text-2xl font-bold tracking-tight">{t.targets.title}</h1>
            <p className="text-sm text-muted-foreground mt-1">{t.targets.subtitle}</p>
          </div>
          <div className="flex items-center gap-2">
            <YamlExportButton getPayload={() => payload} size="sm" />
            <Button size="sm" className="gap-1.5" disabled={!writable} onClick={openCreatePicker}>
              <Plus className="h-4 w-4" aria-hidden="true" />
              {t.targets.addTarget}
            </Button>
          </div>
        </div>

        {/* Read-only warning */}
        {!writable && (
          <Alert variant="warning">
            <Info className="h-4 w-4" />
            <AlertDescription>{t.common.readonlyBanner}</AlertDescription>
          </Alert>
        )}

        {/* Feedback banner */}
        {banner && (
          <Alert variant={banner.kind === 'error' ? 'destructive' : 'default'}>
            {banner.kind === 'error'
              ? <AlertCircle className="h-4 w-4" />
              : <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />}
            <AlertDescription>{banner.text}</AlertDescription>
          </Alert>
        )}

        {/* Empty state vs Toolbar + Table */}
        {rows.length === 0 ? (
          <Card className="border-dashed">
            <CardContent className="flex flex-col items-center justify-center py-12 text-center space-y-5">
              <div className="flex h-12 w-12 items-center justify-center rounded-xl bg-muted text-muted-foreground">
                <Cloud className="h-6 w-6" aria-hidden="true" />
              </div>
              <div className="space-y-1">
                <p className="font-medium">{t.targets.emptyTitle}</p>
                <p className="text-sm text-muted-foreground max-w-lg">{t.targets.emptyDesc}</p>
              </div>
              <div className="space-y-2.5 w-full max-w-2xl">
                <p className="text-xs text-muted-foreground">{t.targets.quickStartLabel}</p>
                <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5">
                  {QUICK_START_IDS.map(pid => {
                    const pm = getProviderMeta(pid)
                    const label = locale === 'zh' ? pm.labelZh : pm.labelEn
                    return (
                      <button
                        key={pid}
                        type="button"
                        disabled={!writable}
                        aria-label={`${t.targets.addTarget}: ${label}`}
                        onClick={() => openCreateForProvider(pid)}
                        className="flex items-center gap-2.5 rounded-lg border bg-card p-3 text-left transition-colors hover:border-primary/50 hover:bg-accent/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                      >
                        <TargetProviderIcon provider={pid} size="sm" />
                        <span className="text-sm font-medium truncate">{label}</span>
                      </button>
                    )
                  })}
                </div>
              </div>
              <Button size="sm" className="gap-1.5" disabled={!writable} onClick={openCreatePicker}>
                <Plus className="h-4 w-4" aria-hidden="true" />
                {t.targets.addTarget}
              </Button>
            </CardContent>
          </Card>
        ) : (
          <div className="space-y-3">
            {/* Filter Toolbar */}
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2 flex-1 min-w-[240px]">
                <div className="relative flex-1 min-w-[200px] max-w-xs">
                  <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
                  <Input
                    value={search}
                    onChange={e => setSearch(e.target.value)}
                    placeholder={t.targets.searchPlaceholder}
                    aria-label={t.targets.searchPlaceholder}
                    className="pl-9 h-9"
                  />
                </div>
                <div className="inline-flex items-center rounded-md border bg-muted/40 p-0.5 flex-wrap" role="group" aria-label={t.targets.colType}>
                  {categoryLabels.map(cat => (
                    <button
                      key={cat.key}
                      type="button"
                      aria-pressed={catFilter === cat.key}
                      onClick={() => setCatFilter(cat.key)}
                      className={`rounded-sm px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring ${
                        catFilter === cat.key
                          ? 'bg-background text-foreground shadow-xs'
                          : 'text-muted-foreground hover:text-foreground'
                      }`}
                    >
                      {cat.label}
                    </button>
                  ))}
                </div>
              </div>
              <span role="status" aria-live="polite" className="text-xs text-muted-foreground tabular-nums">
                {interpolate(t.targets.totalCount, { n: filteredRows.length })}
              </span>
            </div>

            {/* 6-Column Target Table */}
            <div className="rounded-lg border bg-card shadow-xs">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead className="w-16 whitespace-nowrap text-center">{t.targets.colIndex}</TableHead>
                    <TableHead className="min-w-[14rem] whitespace-nowrap">{t.targets.colTarget}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.targets.colType}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.targets.colTasks}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.targets.colLastSync}</TableHead>
                    <TableHead className="w-[100px] whitespace-nowrap text-right">{t.targets.colActions}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredRows.length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={6} className="h-24 text-center text-sm text-muted-foreground">
                        {t.targets.noMatch}
                      </TableCell>
                    </TableRow>
                  ) : (
                    filteredRows.map((row, idx) => {
                      const probe = rowProbes[row.id] ?? { status: 'idle' }
                      const sum = row.summary
                      const isSyncFailed = sum?.last_status === 'failed'
                      const probeTooltip =
                        probe.status === 'testing'
                          ? t.targets.testTooltipTesting
                          : probe.status === 'ok'
                            ? (probe.message || t.targets.testTooltipOk)
                            : probe.status === 'error'
                              ? interpolate(t.targets.testTooltipErr, { error: probe.message ?? '' })
                              : t.targets.testTooltipIdle

                      return (
                        <TableRow key={row.id}>
                          <TableCell className="text-center font-mono text-xs text-muted-foreground tabular-nums whitespace-nowrap">
                            {idx + 1}
                          </TableCell>

                          <TableCell>
                            <div className="flex items-center gap-3 min-w-0">
                              <TargetProviderIcon provider={row.provider} size="md" />
                              <div className="min-w-0">
                                <div className="font-medium text-foreground truncate">{row.name}</div>
                                <div className="text-xs text-muted-foreground font-mono truncate max-w-[300px]" title={row.subtitle}>
                                  {row.subtitle}
                                </div>
                              </div>
                            </div>
                          </TableCell>

                          <TableCell className="whitespace-nowrap">
                            <Badge variant="secondary" className="font-normal">
                              {providerLabel(row.provider, locale)}
                            </Badge>
                          </TableCell>

                          <TableCell className="whitespace-nowrap">
                            <button
                              type="button"
                              onClick={() => void navigate('/backups')}
                              className="inline-flex items-center rounded-md px-2 py-0.5 text-xs transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                            >
                              {row.linkedTaskCount > 0 ? (
                                <span className="font-medium text-foreground tabular-nums">
                                  {interpolate(t.targets.boundCount, { n: row.linkedTaskCount })}
                                </span>
                              ) : (
                                <span className="text-muted-foreground">{t.targets.unbound}</span>
                              )}
                            </button>
                          </TableCell>

                          <TableCell className="whitespace-nowrap">
                            {isSyncFailed ? (
                              <div className="inline-flex items-center gap-2">
                                {sum?.last_synced_at && (
                                  <span className="font-mono text-xs tabular-nums text-muted-foreground">
                                    {formatDateShort(sum.last_synced_at)}
                                  </span>
                                )}
                                <button
                                  type="button"
                                  onClick={() => setFailureDetail({
                                    target: row.name,
                                    error: sum?.last_error || t.targets.syncFailed,
                                    time: sum?.last_synced_at,
                                  })}
                                  className="inline-flex items-center gap-1 rounded-md border border-destructive/30 bg-destructive/10 px-2 py-0.5 text-xs font-medium text-destructive hover:bg-destructive/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                >
                                  <AlertCircle className="h-3 w-3 shrink-0" aria-hidden="true" />
                                  <span>{t.targets.syncFailed}</span>
                                </button>
                              </div>
                            ) : sum?.last_synced_at ? (
                              <div className="inline-flex items-center gap-2 text-xs">
                                <span className="font-mono tabular-nums text-muted-foreground">
                                  {formatDateShort(sum.last_synced_at)}
                                </span>
                                <span className="text-emerald-700 dark:text-emerald-400 tabular-nums">
                                  {interpolate(t.targets.syncedRepos, { n: sum.last_synced_count })}
                                </span>
                              </div>
                            ) : (sum?.last_synced_count ?? 0) > 0 ? (
                              <span className="text-xs text-muted-foreground tabular-nums">
                                {interpolate(t.targets.syncedRepos, { n: sum?.last_synced_count ?? 0 })}
                              </span>
                            ) : (
                              <span className="text-xs text-muted-foreground">{t.targets.neverSynced}</span>
                            )}
                          </TableCell>

                          <TableCell className="text-right whitespace-nowrap">
                            <div className="inline-flex items-center justify-end gap-1">
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    className={`h-8 w-8 ${
                                      probe.status === 'ok'
                                        ? 'text-emerald-600 hover:text-emerald-700 dark:text-emerald-400'
                                        : probe.status === 'error'
                                          ? 'text-destructive hover:text-destructive'
                                          : 'text-muted-foreground hover:text-foreground'
                                    }`}
                                    disabled={probe.status === 'testing'}
                                    aria-label={probeTooltip}
                                    onClick={() => void runRowTest(row)}
                                  >
                                    {probe.status === 'testing' ? (
                                      <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                                    ) : probe.status === 'ok' ? (
                                      <CheckCircle2 className="h-4 w-4" aria-hidden="true" />
                                    ) : probe.status === 'error' ? (
                                      <AlertCircle className="h-4 w-4" aria-hidden="true" />
                                    ) : (
                                      <PlugZap className="h-4 w-4" aria-hidden="true" />
                                    )}
                                  </Button>
                                </TooltipTrigger>
                                <TooltipContent side="left" className="max-w-xs break-words">
                                  {probeTooltip}
                                </TooltipContent>
                              </Tooltip>

                              <DropdownMenu>
                                <DropdownMenuTrigger asChild>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    className="h-8 w-8 text-muted-foreground hover:text-foreground"
                                    aria-label={t.targets.moreActions}
                                  >
                                    <MoreHorizontal className="h-4 w-4" aria-hidden="true" />
                                  </Button>
                                </DropdownMenuTrigger>
                                <DropdownMenuContent align="end">
                                  <DropdownMenuItem
                                    role="menuitem"
                                    disabled={!writable}
                                    onSelect={() => openEdit(row)}
                                  >
                                    <Pencil className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                                    {t.common.edit}
                                  </DropdownMenuItem>
                                  <DropdownMenuSeparator />
                                  <DropdownMenuItem
                                    role="menuitem"
                                    disabled={!writable}
                                    className="text-destructive focus:text-destructive"
                                    onSelect={() => setDeleteRow(row)}
                                  >
                                    <Trash2 className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                                    {t.common.delete}
                                  </DropdownMenuItem>
                                </DropdownMenuContent>
                              </DropdownMenu>
                            </div>
                          </TableCell>
                        </TableRow>
                      )
                    })
                  )}
                </TableBody>
              </Table>
            </div>
          </div>
        )}

        {/* ── Two-Step Create / Edit Dialog ──────────────────────────────────────── */}
        <Dialog open={dialogOpen} onOpenChange={open => { if (!open) closeDialog() }}>
          <DialogContent className={dialogStep === 'pick' ? 'sm:max-w-2xl max-h-[90vh] overflow-y-auto' : 'sm:max-w-lg max-h-[90vh] overflow-y-auto'}>
            {dialogStep === 'pick' ? (
              <>
                <DialogHeader>
                  <DialogTitle>{t.targets.chooseTypeTitle}</DialogTitle>
                  <DialogDescription>{t.targets.chooseTypeDesc}</DialogDescription>
                </DialogHeader>

                <div className="space-y-5 py-2">
                  {(['git', 'cloud', 'storage'] as const).map(cat => {
                    const catTitle =
                      cat === 'git' ? t.targets.catGit : cat === 'cloud' ? t.targets.catCloud : t.targets.catStorage
                    const items = TARGET_PROVIDERS.filter(p => p.category === cat)
                    return (
                      <div key={cat} className="space-y-2.5">
                        <h3 className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                          {catTitle}
                        </h3>
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                          {items.map(pm => {
                            const label = locale === 'zh' ? pm.labelZh : pm.labelEn
                            const desc = locale === 'zh' ? pm.descZh : pm.descEn
                            return (
                              <button
                                key={pm.id}
                                type="button"
                                aria-label={`${label}: ${desc}`}
                                onClick={() => {
                                  setForm(emptyForm(pm.id))
                                  resetFormTransient()
                                  setDialogStep('form')
                                }}
                                className="flex items-start gap-3 rounded-lg border bg-card p-3 text-left transition-colors hover:border-primary/60 hover:bg-accent/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                              >
                                <TargetProviderIcon provider={pm.id} size="md" />
                                <div className="min-w-0 flex-1 space-y-0.5">
                                  <div className="font-medium text-sm text-foreground">{label}</div>
                                  <p className="text-xs text-muted-foreground leading-relaxed line-clamp-2">{desc}</p>
                                </div>
                              </button>
                            )
                          })}
                        </div>
                      </div>
                    )
                  })}
                </div>
              </>
            ) : (
              <>
                <DialogHeader>
                  <div className="flex items-center gap-2">
                    {!editingRow && (
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        className="h-7 w-7 -ml-1"
                        aria-label={t.targets.changeType}
                        onClick={() => {
                          resetFormTransient()
                          setDialogStep('pick')
                        }}
                      >
                        <ArrowLeft className="h-4 w-4" aria-hidden="true" />
                      </Button>
                    )}
                    <TargetProviderIcon provider={form.provider} size="sm" />
                    <DialogTitle>
                      {editingRow
                        ? `${t.targets.editTarget} · ${providerLabel(form.provider, locale)}`
                        : `${t.targets.addTarget} · ${providerLabel(form.provider, locale)}`}
                    </DialogTitle>
                  </div>
                  <DialogDescription>
                    {locale === 'zh' ? activeMeta.descZh : activeMeta.descEn}
                  </DialogDescription>
                </DialogHeader>

                <div className="space-y-4 py-1">
                  {/* Target Display Name */}
                  <div className="space-y-1.5">
                    <Label htmlFor="tg-name">{t.targets.targetName}</Label>
                    <Input
                      id="tg-name"
                      value={form.name}
                      onChange={e => setForm(prev => ({ ...prev, name: e.target.value }))}
                      placeholder={t.targets.targetNamePlaceholder}
                    />
                  </div>

                  {/* ── Git Platform Fields (GitHub / Gitea / Forgejo / GitLab) ── */}
                  {activeMeta.authKind === 'token' && (
                    <>
                      {(form.provider === 'gitea' || form.provider === 'forgejo' || form.provider === 'gitlab') && (
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-base-url">{t.targets.baseUrl}</Label>
                          <Input
                            id="tg-base-url"
                            value={form.base_url}
                            onChange={e => setForm(prev => ({ ...prev, base_url: e.target.value }))}
                            placeholder={form.provider === 'gitlab' ? t.targets.gitlabUrlPlaceholder : t.targets.baseUrlPlaceholder}
                            className="font-mono text-sm"
                          />
                        </div>
                      )}

                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-owner">{t.targets.targetOwner}</Label>
                          <Input
                            id="tg-owner"
                            value={form.target_owner}
                            onChange={e => setForm(prev => ({ ...prev, target_owner: e.target.value }))}
                            placeholder={t.targets.targetOwnerPlaceholder}
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-vis">{t.targets.visibility}</Label>
                          <Select
                            value={form.visibility}
                            onValueChange={v => setForm(prev => ({ ...prev, visibility: v as 'source' | 'private' }))}
                          >
                            <SelectTrigger id="tg-vis"><SelectValue /></SelectTrigger>
                            <SelectContent>
                              <SelectItem value="private">{t.targets.visibilityPrivate}</SelectItem>
                              <SelectItem value="source">{t.targets.visibilitySource}</SelectItem>
                            </SelectContent>
                          </Select>
                        </div>
                      </div>

                      {/* Write Token Input with Eye Reveal */}
                      <div className="space-y-1.5">
                        <Label htmlFor="tg-token">{t.targets.tokenLabel}</Label>
                        <div className="relative">
                          <Input
                            id="tg-token"
                            type={showSecret ? 'text' : 'password'}
                            value={isMaskedPlaceholder ? MASK_SENTINEL : form.secret}
                            onChange={e => {
                              const nextVal = e.target.value
                              if (isMaskedPlaceholder) {
                                const stripped = nextVal.replace(/•/g, '')
                                setSecretDirty(true)
                                setForm(prev => ({ ...prev, secret: stripped }))
                              } else {
                                setSecretDirty(true)
                                setForm(prev => ({ ...prev, secret: nextVal }))
                              }
                            }}
                            placeholder={t.targets.tokenPlaceholder}
                            autoComplete="new-password"
                            className="pr-10 font-mono text-sm"
                          />
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            className="absolute right-1 top-1/2 -translate-y-1/2 h-7 w-7 text-muted-foreground hover:text-foreground"
                            disabled={revealingSecret}
                            aria-label={showSecret ? t.accounts.hideToken : t.accounts.showToken}
                            onClick={() => void toggleSecretVisibility()}
                          >
                            {revealingSecret ? (
                              <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                            ) : showSecret ? (
                              <EyeOff className="h-4 w-4" aria-hidden="true" />
                            ) : (
                              <Eye className="h-4 w-4" aria-hidden="true" />
                            )}
                          </Button>
                        </div>
                        <p className="text-xs text-muted-foreground flex items-start gap-1.5">
                          <ShieldCheck className="h-3.5 w-3.5 mt-0.5 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                          <span>
                            {editingRow && form.secret_configured && !secretDirty
                              ? t.accounts.tokenSavedHint
                              : t.targets.tokenWriteNote}
                          </span>
                        </p>
                      </div>
                    </>
                  )}

                  {/* ── Cloud Drive OAuth Fields (1Panel-style 3-Step Guide + rclone Quick Import) ── */}
                  {activeMeta.authKind === 'oauth' && (() => {
                    const guide = OAUTH_GUIDES[form.provider]
                    const guideSteps = guide ? (locale === 'zh' ? guide.stepsZh : guide.stepsEn) : []
                    const isLocalPreset = form.oauth_redirect_uri === 'http://localhost:8080'

                    return (
                      <>
                        {/* Aliyun Drive honest WebDAV recommendation */}
                        {form.provider === 'aliyundrive' && !editingRow && (
                          <div className="rounded-lg border border-amber-500/35 bg-amber-500/10 p-3.5 space-y-2">
                            <p className="text-xs font-semibold text-amber-800 dark:text-amber-300">
                              {t.targets.oauthAliyunWebdavTitle}
                            </p>
                            <p className="text-xs text-amber-800/90 dark:text-amber-300/90 leading-relaxed">
                              {t.targets.oauthAliyunWebdavDesc}
                            </p>
                            <Button
                              type="button"
                              size="sm"
                              variant="outline"
                              className="h-7 text-xs bg-background"
                              onClick={() => {
                                const keptName = form.name
                                setForm({ ...emptyForm('webdav'), name: keptName })
                                resetFormTransient()
                              }}
                            >
                              {t.targets.oauthAliyunSwitchWebdav}
                            </Button>
                          </div>
                        )}

                        {/* Authorization Status Header */}
                        {form.oauth_connected && (
                          <div className="flex items-center justify-between gap-2 rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3.5 py-2.5">
                            <div className="flex items-center gap-2 text-xs font-medium text-emerald-700 dark:text-emerald-300">
                              <CheckCircle2 className="h-4 w-4 shrink-0" aria-hidden="true" />
                              <span>
                                {interpolate(t.targets.oauthConnected, {
                                  account: form.oauth_account || providerLabel(form.provider, locale),
                                })}
                              </span>
                            </div>
                          </div>
                        )}

                        {/* Dual-Mode Tabs: 1Panel Guided OAuth vs rclone Quick Import */}
                        <Tabs
                          value={oauthTab}
                          onValueChange={v => {
                            setOauthBusy(false)
                            setOauthTab(v as 'guide' | 'rclone')
                            setDialogErr(null)
                            setForm(prev => ({
                              ...prev,
                              oauth_pending_state: '',
                              oauth_code_input: '',
                            }))
                          }}
                        >
                          <TabsList className="grid w-full grid-cols-2 h-9">
                            <TabsTrigger value="guide" className="text-xs">
                              {t.targets.oauthTabGuide}
                            </TabsTrigger>
                            <TabsTrigger value="rclone" className="text-xs gap-1.5">
                              <Terminal className="h-3.5 w-3.5" aria-hidden="true" />
                              {t.targets.oauthTabRclone}
                            </TabsTrigger>
                          </TabsList>

                          {/* Tab 1: 1Panel-style 3-step self-service OAuth */}
                          <TabsContent value="guide" className="space-y-3 pt-2">
                            {providerServerOAuthReady ? (
                              <div className="rounded-lg border bg-muted/25 p-3.5 space-y-2.5">
                                <p className="text-xs text-muted-foreground">{t.targets.oauthCardDesc}</p>
                                <Button
                                  type="button"
                                  variant={form.oauth_connected ? 'outline' : 'default'}
                                  size="sm"
                                  className="gap-2 w-full"
                                  disabled={oauthBusy}
                                  onClick={() => void handleStartOAuth()}
                                >
                                  {oauthBusy ? (
                                    <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                                  ) : (
                                    <ExternalLink className="h-4 w-4" aria-hidden="true" />
                                  )}
                                  {oauthBusy
                                    ? t.targets.oauthAuthorizing
                                    : form.oauth_connected
                                      ? t.targets.oauthReauthBtn
                                      : interpolate(t.targets.oauthBtn, { provider: providerLabel(form.provider, locale) })}
                                </Button>
                              </div>
                            ) : (
                              <div className="rounded-lg border bg-muted/20 p-3.5 space-y-3.5">
                                <p className="text-xs text-muted-foreground leading-relaxed">
                                  {t.targets.oauthNotConfiguredHint}
                                </p>

                                {/* Step 1: App Credentials + Collapsible Guide */}
                                <div className="space-y-2.5">
                                  <div className="flex items-center justify-between gap-2">
                                    <span className="text-xs font-semibold text-foreground">{t.targets.oauthStep1}</span>
                                    {guide && (
                                      <a
                                        href={guide.consoleUrl}
                                        target="_blank"
                                        rel="noreferrer noopener"
                                        className="inline-flex items-center gap-1 text-[11px] font-medium text-primary hover:underline"
                                      >
                                        <span>{t.targets.oauthOpenConsole}</span>
                                        <ExternalLink className="h-3 w-3" aria-hidden="true" />
                                      </a>
                                    )}
                                  </div>

                                  {guide && guideSteps.length > 0 && (
                                    <Accordion type="single" collapsible className="rounded-md border bg-background px-2.5">
                                      <AccordionItem value="how-to" className="border-b-0">
                                        <AccordionTrigger className="text-[11px] font-medium py-2 hover:no-underline text-muted-foreground">
                                          {t.targets.oauthHowToGet}
                                        </AccordionTrigger>
                                        <AccordionContent className="pb-2.5">
                                          <ol className="list-decimal pl-4 space-y-1 text-[11px] text-muted-foreground leading-relaxed">
                                            {guideSteps.map((st, i) => (
                                              <li key={i}>{st}</li>
                                            ))}
                                          </ol>
                                        </AccordionContent>
                                      </AccordionItem>
                                    </Accordion>
                                  )}

                                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                                    <div className="space-y-1">
                                      <Label htmlFor="tg-oauth-cid" className="text-xs">Client ID</Label>
                                      <Input
                                        id="tg-oauth-cid"
                                        value={form.oauth_client_id}
                                        onChange={e => setForm(prev => ({ ...prev, oauth_client_id: e.target.value }))}
                                        className="h-8 font-mono text-xs bg-background"
                                      />
                                    </div>
                                    <div className="space-y-1">
                                      <Label htmlFor="tg-oauth-csec" className="text-xs">Client Secret</Label>
                                      <Input
                                        id="tg-oauth-csec"
                                        type="password"
                                        value={form.oauth_client_secret}
                                        onChange={e => setForm(prev => ({ ...prev, oauth_client_secret: e.target.value }))}
                                        placeholder={form.client_secret_configured ? '••••••••' : ''}
                                        autoComplete="new-password"
                                        className="h-8 font-mono text-xs bg-background"
                                      />
                                    </div>
                                  </div>

                                  <div className="space-y-1">
                                    <div className="flex items-center justify-between gap-2">
                                      <Label htmlFor="tg-oauth-redir" className="text-xs">{t.targets.oauthRedirectUri}</Label>
                                      {!isLocalPreset && (
                                        <button
                                          type="button"
                                          onClick={() => setForm(prev => ({ ...prev, oauth_redirect_uri: 'http://localhost:8080' }))}
                                          className="text-[11px] text-primary hover:underline"
                                        >
                                          {t.targets.oauthRedirectLocalPreset}
                                        </button>
                                      )}
                                    </div>
                                    <div className="flex items-center gap-1.5">
                                      <Input
                                        id="tg-oauth-redir"
                                        value={form.oauth_redirect_uri}
                                        onChange={e => setForm(prev => ({ ...prev, oauth_redirect_uri: e.target.value }))}
                                        className="h-8 font-mono text-xs bg-background"
                                      />
                                      <Button
                                        type="button"
                                        variant="outline"
                                        size="icon"
                                        className="h-8 w-8 shrink-0"
                                        aria-label={copiedSnippet === 'redir' ? t.repos.copied : t.targets.oauthRedirectCopy}
                                        onClick={() => void copyHelperText('redir', form.oauth_redirect_uri)}
                                      >
                                        {copiedSnippet === 'redir'
                                          ? <Check className="h-3.5 w-3.5 text-emerald-500" aria-hidden="true" />
                                          : <Copy className="h-3.5 w-3.5" aria-hidden="true" />}
                                      </Button>
                                    </div>
                                    <p className="text-[11px] text-muted-foreground leading-relaxed">
                                      {t.targets.oauthRedirectHint}
                                    </p>
                                  </div>
                                </div>

                                {/* Step 2: Launch Official Authorization */}
                                <div className="space-y-2 pt-1 border-t">
                                  <span className="text-xs font-semibold text-foreground block">{t.targets.oauthStep2}</span>
                                  <Button
                                    type="button"
                                    variant={form.oauth_connected ? 'outline' : 'default'}
                                    size="sm"
                                    className="gap-2 w-full"
                                    disabled={oauthBusy || !canStartBrowserOAuth}
                                    onClick={() => void handleStartOAuth()}
                                  >
                                    {oauthBusy ? (
                                      <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                                    ) : (
                                      <ExternalLink className="h-4 w-4" aria-hidden="true" />
                                    )}
                                    {oauthBusy
                                      ? t.targets.oauthAuthorizing
                                      : form.oauth_connected
                                        ? t.targets.oauthReauthBtn
                                        : interpolate(t.targets.oauthBtn, { provider: providerLabel(form.provider, locale) })}
                                  </Button>
                                </div>

                                {/* Step 3: Paste Redirected URL or Code */}
                                <div className="space-y-1.5 pt-1 border-t">
                                  <Label htmlFor="tg-oauth-code" className="text-xs font-semibold text-foreground block">
                                    {t.targets.oauthStep3}
                                  </Label>
                                  <div className="flex items-center gap-2">
                                    <Input
                                      id="tg-oauth-code"
                                      value={form.oauth_code_input}
                                      onChange={e => setForm(prev => ({ ...prev, oauth_code_input: e.target.value }))}
                                      placeholder={t.targets.oauthCodePlaceholder}
                                      aria-describedby={dialogErr ? 'tg-oauth-code-help target-dialog-error' : 'tg-oauth-code-help'}
                                      className="h-8 font-mono text-xs bg-background"
                                    />
                                    <Button
                                      type="button"
                                      variant="secondary"
                                      size="sm"
                                      className="h-8 shrink-0 text-xs"
                                      disabled={oauthExchanging || !form.oauth_code_input.trim()}
                                      onClick={() => void handleExchangeOAuthCode()}
                                    >
                                      {oauthExchanging
                                        ? <Loader2 className="h-3.5 w-3.5 animate-spin mr-1" aria-hidden="true" />
                                        : null}
                                      {oauthExchanging ? t.targets.oauthExchanging : t.targets.oauthExchangeBtn}
                                    </Button>
                                  </div>
                                  <p id="tg-oauth-code-help" className="sr-only">
                                    {t.targets.oauthCodePlaceholder}
                                  </p>
                                  {form.oauth_connected && (
                                    <div
                                      role="status"
                                      aria-live="polite"
                                      className="flex items-center gap-2 rounded-md border border-emerald-500/35 bg-emerald-500/10 px-2.5 py-2 text-xs font-medium text-emerald-800 dark:text-emerald-200 mt-1"
                                    >
                                      <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                                      <span>
                                        {interpolate(t.targets.oauthExchangeSuccess, {
                                          account: form.oauth_account || providerLabel(form.provider, locale),
                                        })}
                                      </span>
                                    </div>
                                  )}
                                </div>
                              </div>
                            )}
                          </TabsContent>

                          {/* Tab 2: rclone authorize Quick Import */}
                          <TabsContent value="rclone" className="space-y-3 pt-2">
                            <div className="rounded-lg border bg-muted/20 p-3.5 space-y-3">
                              <p className="text-xs text-muted-foreground leading-relaxed">
                                {t.targets.oauthRcloneDesc}
                              </p>
                              {guide && (
                                <div className="flex items-center gap-2">
                                  <code className="flex-1 rounded-md border bg-background px-2.5 py-1.5 text-xs font-mono">
                                    {guide.rcloneCommand}
                                  </code>
                                  <Button
                                    type="button"
                                    variant="outline"
                                    size="icon"
                                    className="h-8 w-8 shrink-0"
                                    aria-label={copiedSnippet === 'rclone-cmd' ? t.repos.copied : t.targets.oauthRcloneCopyCmd}
                                    onClick={() => void copyHelperText('rclone-cmd', guide.rcloneCommand)}
                                  >
                                    {copiedSnippet === 'rclone-cmd'
                                      ? <Check className="h-3.5 w-3.5 text-emerald-500" aria-hidden="true" />
                                      : <Copy className="h-3.5 w-3.5" aria-hidden="true" />}
                                  </Button>
                                </div>
                              )}
                              <div className="space-y-1.5">
                                <Label htmlFor="tg-oauth-manual" className="text-xs">{t.targets.oauthManualToken}</Label>
                                <textarea
                                  id="tg-oauth-manual"
                                  rows={3}
                                  aria-describedby={dialogErr ? 'target-dialog-error' : undefined}
                                  value={form.oauth_manual_token}
                                  onChange={e => setForm(prev => ({ ...prev, oauth_manual_token: e.target.value }))}
                                  placeholder={t.targets.oauthManualTokenPlaceholder}
                                  className="w-full rounded-md border border-input bg-background px-3 py-2 text-xs font-mono focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                />
                              </div>
                            </div>
                          </TabsContent>
                        </Tabs>

                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                          <div className="space-y-1.5">
                            <Label htmlFor="tg-oauth-folder">{t.targets.remoteFolder}</Label>
                            <Input
                              id="tg-oauth-folder"
                              value={form.remote_path}
                              onChange={e => setForm(prev => ({ ...prev, remote_path: e.target.value }))}
                              placeholder={t.targets.remoteFolderPlaceholder}
                              className="font-mono text-sm"
                            />
                          </div>
                          <div className="space-y-1.5">
                            <Label htmlFor="tg-oauth-mode">{t.targets.rcloneMode}</Label>
                            <Select
                              value={form.mode}
                              onValueChange={v => setForm(prev => ({ ...prev, mode: v as 'copy' | 'sync' }))}
                            >
                              <SelectTrigger id="tg-oauth-mode"><SelectValue /></SelectTrigger>
                              <SelectContent>
                                <SelectItem value="copy">{t.targets.modeCopy}</SelectItem>
                                <SelectItem value="sync">{t.targets.modeSync}</SelectItem>
                              </SelectContent>
                            </Select>
                          </div>
                        </div>

                        {form.mode === 'sync' && (
                          <div className="space-y-1.5">
                            <Label htmlFor="tg-oauth-bdir">{t.targets.backupDir}</Label>
                            <Input
                              id="tg-oauth-bdir"
                              value={form.backup_dir}
                              onChange={e => setForm(prev => ({ ...prev, backup_dir: e.target.value }))}
                              placeholder="/octobackup-archive"
                              className="font-mono text-sm"
                            />
                          </div>
                        )}
                      </>
                    )
                  })()}

                  {/* ── S3 / Cloudflare R2 Fields ── */}
                  {activeMeta.authKind === 's3' && (
                    <>
                      <div className="space-y-1.5">
                        <Label htmlFor="tg-s3-ep">{t.targets.s3Endpoint}</Label>
                        <Input
                          id="tg-s3-ep"
                          value={form.endpoint}
                          onChange={e => setForm(prev => ({ ...prev, endpoint: e.target.value }))}
                          placeholder={t.targets.s3EndpointPlaceholder}
                          className="font-mono text-sm"
                        />
                      </div>
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-s3-bucket">{t.targets.s3Bucket}</Label>
                          <Input
                            id="tg-s3-bucket"
                            value={form.bucket}
                            onChange={e => setForm(prev => ({ ...prev, bucket: e.target.value }))}
                            placeholder={t.targets.s3BucketPlaceholder}
                            className="font-mono text-sm"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-s3-region">{t.targets.s3Region}</Label>
                          <Input
                            id="tg-s3-region"
                            value={form.region}
                            onChange={e => setForm(prev => ({ ...prev, region: e.target.value }))}
                            placeholder={t.targets.s3RegionPlaceholder}
                            className="font-mono text-sm"
                          />
                        </div>
                      </div>
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-s3-ak">{t.targets.s3AccessKey}</Label>
                          <Input
                            id="tg-s3-ak"
                            value={form.access_key}
                            onChange={e => setForm(prev => ({ ...prev, access_key: e.target.value }))}
                            className="font-mono text-sm"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-s3-sk">{t.targets.s3SecretKey}</Label>
                          <div className="relative">
                            <Input
                              id="tg-s3-sk"
                              type={showSecret ? 'text' : 'password'}
                              value={isMaskedPlaceholder ? MASK_SENTINEL : form.secret}
                              onChange={e => {
                                const nextVal = e.target.value
                                setSecretDirty(true)
                                setForm(prev => ({ ...prev, secret: isMaskedPlaceholder ? nextVal.replace(/•/g, '') : nextVal }))
                              }}
                              autoComplete="new-password"
                              className="pr-10 font-mono text-sm"
                            />
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon"
                              className="absolute right-1 top-1/2 -translate-y-1/2 h-7 w-7 text-muted-foreground hover:text-foreground"
                              disabled={revealingSecret}
                              aria-label={showSecret ? t.accounts.hideToken : t.accounts.showToken}
                              onClick={() => void toggleSecretVisibility()}
                            >
                              {revealingSecret
                                ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                                : showSecret
                                  ? <EyeOff className="h-4 w-4" aria-hidden="true" />
                                  : <Eye className="h-4 w-4" aria-hidden="true" />}
                            </Button>
                          </div>
                        </div>
                      </div>
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-s3-prefix">{t.targets.s3Prefix}</Label>
                          <Input
                            id="tg-s3-prefix"
                            value={form.remote_path}
                            onChange={e => setForm(prev => ({ ...prev, remote_path: e.target.value }))}
                            placeholder="/octobackup"
                            className="font-mono text-sm"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-s3-mode">{t.targets.rcloneMode}</Label>
                          <Select
                            value={form.mode}
                            onValueChange={v => setForm(prev => ({ ...prev, mode: v as 'copy' | 'sync' }))}
                          >
                            <SelectTrigger id="tg-s3-mode"><SelectValue /></SelectTrigger>
                            <SelectContent>
                              <SelectItem value="copy">{t.targets.modeCopy}</SelectItem>
                              <SelectItem value="sync">{t.targets.modeSync}</SelectItem>
                            </SelectContent>
                          </Select>
                        </div>
                      </div>
                      {form.mode === 'sync' && (
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-s3-bdir">{t.targets.backupDir}</Label>
                          <Input
                            id="tg-s3-bdir"
                            value={form.backup_dir}
                            onChange={e => setForm(prev => ({ ...prev, backup_dir: e.target.value }))}
                            placeholder="/octobackup-archive"
                            className="font-mono text-sm"
                          />
                        </div>
                      )}
                    </>
                  )}

                  {/* ── WebDAV Fields ── */}
                  {activeMeta.authKind === 'webdav' && (
                    <>
                      <div className="space-y-1.5">
                        <Label htmlFor="tg-dav-url">{t.targets.webdavUrl}</Label>
                        <Input
                          id="tg-dav-url"
                          value={form.webdav_url}
                          onChange={e => setForm(prev => ({ ...prev, webdav_url: e.target.value }))}
                          placeholder={t.targets.webdavUrlPlaceholder}
                          className="font-mono text-sm"
                        />
                      </div>
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-dav-user">{t.targets.webdavUser}</Label>
                          <Input
                            id="tg-dav-user"
                            value={form.webdav_user}
                            onChange={e => setForm(prev => ({ ...prev, webdav_user: e.target.value }))}
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-dav-pass">{t.targets.webdavPass}</Label>
                          <div className="relative">
                            <Input
                              id="tg-dav-pass"
                              type={showSecret ? 'text' : 'password'}
                              value={isMaskedPlaceholder ? MASK_SENTINEL : form.secret}
                              onChange={e => {
                                const nextVal = e.target.value
                                setSecretDirty(true)
                                setForm(prev => ({ ...prev, secret: isMaskedPlaceholder ? nextVal.replace(/•/g, '') : nextVal }))
                              }}
                              autoComplete="new-password"
                              className="pr-10 font-mono text-sm"
                            />
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon"
                              className="absolute right-1 top-1/2 -translate-y-1/2 h-7 w-7 text-muted-foreground hover:text-foreground"
                              disabled={revealingSecret}
                              aria-label={showSecret ? t.accounts.hideToken : t.accounts.showToken}
                              onClick={() => void toggleSecretVisibility()}
                            >
                              {revealingSecret
                                ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                                : showSecret
                                  ? <EyeOff className="h-4 w-4" aria-hidden="true" />
                                  : <Eye className="h-4 w-4" aria-hidden="true" />}
                            </Button>
                          </div>
                        </div>
                      </div>
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-dav-folder">{t.targets.remoteFolder}</Label>
                          <Input
                            id="tg-dav-folder"
                            value={form.remote_path}
                            onChange={e => setForm(prev => ({ ...prev, remote_path: e.target.value }))}
                            placeholder="/octobackup"
                            className="font-mono text-sm"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-dav-mode">{t.targets.rcloneMode}</Label>
                          <Select
                            value={form.mode}
                            onValueChange={v => setForm(prev => ({ ...prev, mode: v as 'copy' | 'sync' }))}
                          >
                            <SelectTrigger id="tg-dav-mode"><SelectValue /></SelectTrigger>
                            <SelectContent>
                              <SelectItem value="copy">{t.targets.modeCopy}</SelectItem>
                              <SelectItem value="sync">{t.targets.modeSync}</SelectItem>
                            </SelectContent>
                          </Select>
                        </div>
                      </div>
                      {form.mode === 'sync' && (
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-dav-bdir">{t.targets.backupDir}</Label>
                          <Input
                            id="tg-dav-bdir"
                            value={form.backup_dir}
                            onChange={e => setForm(prev => ({ ...prev, backup_dir: e.target.value }))}
                            placeholder="/octobackup-archive"
                            className="font-mono text-sm"
                          />
                        </div>
                      )}
                    </>
                  )}

                  {/* ── Custom rclone Fields ── */}
                  {activeMeta.authKind === 'rclone' && (
                    <>
                      <div className="space-y-1.5">
                        <Label htmlFor="tg-rc-mode">{t.targets.rcloneMode}</Label>
                        <Select
                          value={form.mode}
                          onValueChange={v => setForm(prev => ({ ...prev, mode: v as 'copy' | 'sync' }))}
                        >
                          <SelectTrigger id="tg-rc-mode"><SelectValue /></SelectTrigger>
                          <SelectContent>
                            <SelectItem value="copy">{t.targets.modeCopy}</SelectItem>
                            <SelectItem value="sync">{t.targets.modeSync}</SelectItem>
                          </SelectContent>
                        </Select>
                      </div>
                      <div className="space-y-1.5">
                        <Label htmlFor="tg-rc-remote">{t.targets.remote}</Label>
                        <Input
                          id="tg-rc-remote"
                          value={form.remote}
                          onChange={e => setForm(prev => ({ ...prev, remote: e.target.value }))}
                          placeholder={t.targets.remotePlaceholder}
                          className="font-mono text-sm"
                        />
                      </div>
                      {form.mode === 'sync' && (
                        <div className="space-y-1.5">
                          <Label htmlFor="tg-rc-bdir">{t.targets.backupDir}</Label>
                          <Input
                            id="tg-rc-bdir"
                            value={form.backup_dir}
                            onChange={e => setForm(prev => ({ ...prev, backup_dir: e.target.value }))}
                            placeholder={t.targets.backupDirPlaceholder}
                            className="font-mono text-sm"
                          />
                        </div>
                      )}
                      <Accordion type="single" collapsible className="rounded-lg border px-3">
                        <AccordionItem value="rc-adv" className="border-b-0">
                          <AccordionTrigger className="text-xs font-medium py-2.5 hover:no-underline">
                            {t.targets.advancedRclone}
                          </AccordionTrigger>
                          <AccordionContent className="space-y-3 pb-3">
                            <div className="space-y-1.5">
                              <Label htmlFor="tg-rc-timeout" className="text-xs">{t.targets.timeout}</Label>
                              <Input
                                id="tg-rc-timeout"
                                value={form.timeout}
                                onChange={e => setForm(prev => ({ ...prev, timeout: e.target.value }))}
                                placeholder="30m"
                                className="h-8 font-mono text-xs"
                              />
                            </div>
                            <div className="space-y-1.5">
                              <Label htmlFor="tg-rc-flags" className="text-xs">{t.targets.extraFlags}</Label>
                              <textarea
                                id="tg-rc-flags"
                                rows={3}
                                value={form.extra_flags_raw}
                                onChange={e => setForm(prev => ({ ...prev, extra_flags_raw: e.target.value }))}
                                placeholder={t.targets.extraFlagsPlaceholder}
                                className="w-full rounded-md border border-input bg-background px-3 py-2 text-xs font-mono focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                              />
                            </div>
                          </AccordionContent>
                        </AccordionItem>
                      </Accordion>
                    </>
                  )}

                  {/* Dialog Validation / OAuth / Save Error (kept near footer so always visible) */}
                  {dialogErr && (
                    <Alert variant="destructive" id="target-dialog-error">
                      <AlertCircle className="h-4 w-4" />
                      <AlertDescription className="text-xs break-words">{dialogErr}</AlertDescription>
                    </Alert>
                  )}

                  {/* Dialog Probe Status Feedback */}
                  {dialogProbe.status === 'ok' && (
                    <div
                      role="status"
                      aria-live="polite"
                      className="flex items-start gap-2.5 rounded-lg border border-emerald-500/35 bg-emerald-500/10 px-3.5 py-2.5 text-xs font-medium text-emerald-800 dark:text-emerald-200 leading-relaxed"
                    >
                      <CheckCircle2 className="h-4 w-4 shrink-0 mt-0.5 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                      <span>{dialogProbe.message}</span>
                    </div>
                  )}
                  {dialogProbe.status === 'error' && (
                    <Alert variant="destructive">
                      <AlertCircle className="h-4 w-4" />
                      <AlertDescription className="text-xs break-words">{dialogProbe.message}</AlertDescription>
                    </Alert>
                  )}
                </div>

                <DialogFooter className="flex-col-reverse sm:flex-row sm:justify-between gap-2 pt-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="gap-1.5"
                    disabled={dialogProbe.status === 'testing'}
                    onClick={() => void runDialogTest()}
                  >
                    {dialogProbe.status === 'testing'
                      ? <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                      : <PlugZap className="h-3.5 w-3.5" aria-hidden="true" />}
                    {dialogProbe.status === 'testing' ? t.targets.testTooltipTesting : t.targets.testTooltipIdle}
                  </Button>
                  <div className="flex gap-2 justify-end">
                    <Button type="button" variant="outline" onClick={closeDialog}>
                      {t.common.cancel}
                    </Button>
                    <Button type="button" disabled={saving || !writable} onClick={() => void handleSave()}>
                      {saving ? t.common.saving : t.common.save}
                    </Button>
                  </div>
                </DialogFooter>
              </>
            )}
          </DialogContent>
        </Dialog>

        {/* Sync Failure Detail Dialog */}
        <Dialog open={failureDetail !== null} onOpenChange={open => { if (!open) setFailureDetail(null) }}>
          <DialogContent className="sm:max-w-lg">
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2 text-destructive">
                <AlertCircle className="h-4 w-4 shrink-0" aria-hidden="true" />
                {t.targets.syncFailureTitle}
              </DialogTitle>
              <DialogDescription>
                {failureDetail?.target}
                {failureDetail?.time ? ` · ${formatDateShort(failureDetail.time)}` : ''}
              </DialogDescription>
            </DialogHeader>
            <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-md border border-destructive/25 bg-destructive/5 p-3 text-xs font-mono text-destructive leading-relaxed">
              {failureDetail?.error}
            </pre>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setFailureDetail(null)}>
                {t.common.close}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>

        {/* Delete Confirmation Dialog */}
        <AlertDialog open={deleteRow !== null} onOpenChange={open => { if (!open) setDeleteRow(null) }}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {interpolate(t.targets.deleteTitle, { id: deleteRow?.name ?? '' })}
              </AlertDialogTitle>
              <AlertDialogDescription>{t.targets.deleteDesc}</AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t.common.cancel}</AlertDialogCancel>
              <AlertDialogAction
                className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
                onClick={() => void handleConfirmDelete()}
              >
                {t.common.delete}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </div>
    </TooltipProvider>
  )
}
