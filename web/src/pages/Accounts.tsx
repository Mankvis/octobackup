import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import {
  AlertCircle, AlertTriangle, ArrowRight, CheckCircle2, ExternalLink,
  Eye, EyeOff, Info, KeyRound, Loader2, MoreHorizontal, Pencil,
  PlugZap, Plus, Search, Trash2,
} from 'lucide-react'
import {
  getStatus, probeSource, revealConfigSecret,
  type AccountConfig, type ProbeAccount, type SourceConfig, type SourceSummary, type StatusResponse,
} from '@/lib/api'
import { useI18n, interpolate } from '@/lib/i18n'
import { translateFriendlyError } from '@/lib/logFormatter'
import { formatDateShort } from '@/lib/utils'
import {
  useConfigState, isValidId, mkAccountDraft, platformLabel,
  accountSecret, uniqueId,
} from '@/lib/configUtils'
import { PlatformIcon } from '@/components/PlatformIcon'
import { TokenBadge } from '@/components/TokenBadge'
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
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '@/components/ui/alert-dialog'

interface ProbeState {
  status: 'idle' | 'testing' | 'ok' | 'error'
  count?: number
  message?: string
  account?: ProbeAccount
}

const MASK_SENTINEL = '••••••••••••••••••••••••'

export default function Accounts() {
  const { t, locale } = useI18n()
  const navigate = useNavigate()
  const {
    noAuth, loading, error, writable, parts, payload, saving, reload, commit,
  } = useConfigState()

  const [statusMap, setStatusMap] = useState<Record<string, SourceSummary>>({})
  const [probeMap, setProbeMap] = useState<Record<string, ProbeState>>({})
  const [banner, setBanner] = useState<{ kind: 'success' | 'error'; text: string } | null>(null)
  const [search, setSearch] = useState('')
  const [platformFilter, setPlatformFilter] = useState<string>('all')

  // Failure detail modal (for reading long failure reasons comfortably)
  const [failureDetail, setFailureDetail] = useState<{ account: string; error: string; time?: string } | null>(null)

  // Add / Edit dialog state
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [draft, setDraft] = useState<AccountConfig>(() => mkAccountDraft('my-github'))
  const [draftToken, setDraftToken] = useState('')
  const [tokenDirty, setTokenDirty] = useState(false)
  const [tokenLoaded, setTokenLoaded] = useState(false)
  const [revealingToken, setRevealingToken] = useState(false)
  const [showToken, setShowToken] = useState(false)
  const [dialogErr, setDialogErr] = useState<string | null>(null)
  const [dialogProbe, setDialogProbe] = useState<ProbeState>({ status: 'idle' })

  // Delete dialog state
  const [deleteId, setDeleteId] = useState<string | null>(null)
  const bannerTimerRef = useRef<number | null>(null)

  useEffect(() => {
    return () => {
      if (bannerTimerRef.current !== null) {
        window.clearTimeout(bannerTimerRef.current)
      }
    }
  }, [])

  const loadStatuses = useCallback(async () => {
    if (noAuth) return
    try {
      const s = await getStatus() as StatusResponse
      const list = Array.isArray(s.accounts) ? s.accounts : (Array.isArray(s.sources) ? s.sources : [])
      const next: Record<string, SourceSummary> = {}
      for (const item of list) {
        next[item.id] = item
      }
      setStatusMap(next)
    } catch { /* non-fatal enrichment */ }
  }, [noAuth])

  useEffect(() => {
    void loadStatuses()
  }, [loadStatuses])

  const linkedTasksByAccount = useMemo(() => {
    const map: Record<string, SourceConfig[]> = {}
    for (const src of parts?.sources ?? []) {
      const acctId = src.account_id || src.id
      if (!acctId) continue
      if (!map[acctId]) map[acctId] = []
      map[acctId].push(src)
    }
    return map
  }, [parts?.sources])

  const filteredAccounts = useMemo(() => {
    const list = parts?.accounts ?? []
    const q = search.trim().toLowerCase()
    return list.filter(a => {
      if (platformFilter !== 'all' && a.type !== platformFilter) return false
      if (!q) return true
      const st = statusMap[a.id]
      return (
        a.id.toLowerCase().includes(q) ||
        (a.name?.toLowerCase().includes(q) ?? false) ||
        a.base_url.toLowerCase().includes(q) ||
        (st?.username?.toLowerCase().includes(q) ?? false) ||
        (st?.email?.toLowerCase().includes(q) ?? false)
      )
    })
  }, [parts?.accounts, search, platformFilter, statusMap])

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
      }, 5000)
    }
  }

  function openAdd() {
    const existing = parts?.accounts.map(a => a.id) ?? []
    const fresh = mkAccountDraft(uniqueId('github-account', existing))
    setEditingId(null)
    setDraft(fresh)
    setDraftToken('')
    setTokenDirty(false)
    setTokenLoaded(true)
    setShowToken(false)
    setDialogErr(null)
    setDialogProbe({ status: 'idle' })
    setDialogOpen(true)
  }

  function openEdit(a: AccountConfig) {
    setEditingId(a.id)
    setDraft({ ...a })
    setDraftToken('')
    setTokenDirty(false)
    setTokenLoaded(!a.token_configured)
    setShowToken(false)
    setDialogErr(null)
    setDialogProbe({ status: 'idle' })
    setDialogOpen(true)
  }

  const isMaskedPlaceholder =
    editingId !== null && draft.token_configured && !tokenDirty && !tokenLoaded

  async function handleToggleTokenVisibility() {
    if (showToken) {
      setShowToken(false)
      return
    }
    if (isMaskedPlaceholder && editingId) {
      setRevealingToken(true)
      setDialogErr(null)
      try {
        const res = await revealConfigSecret('account', editingId)
        setDraftToken(res.token)
        setTokenLoaded(true)
        setShowToken(true)
      } catch (e) {
        setDialogErr(e instanceof Error ? e.message : t.accounts.revealFailed)
      } finally {
        setRevealingToken(false)
      }
      return
    }
    setShowToken(true)
  }

  function mergeProbedAccount(accountId: string, account?: ProbeAccount) {
    if (!account || (!account.username && !account.email)) return
    setStatusMap(prev => {
      const existing = prev[accountId]
      return {
        ...prev,
        [accountId]: {
          ...(existing ?? { id: accountId, type: '', repo_count: 0 }),
          username: account.username || existing?.username,
          email: account.email || existing?.email,
        },
      }
    })
  }

  async function testRow(a: AccountConfig) {
    setProbeMap(prev => ({ ...prev, [a.id]: { status: 'testing' } }))
    try {
      const res = await probeSource({
        account_id: a.id,
        type: a.type,
        base_url: a.type === 'github' ? undefined : (a.base_url || undefined),
        token_env: a.token_env || undefined,
      })
      setProbeMap(prev => ({
        ...prev,
        [a.id]: { status: 'ok', count: res.count, account: res.account },
      }))
      mergeProbedAccount(a.id, res.account)
    } catch (e) {
      setProbeMap(prev => ({
        ...prev,
        [a.id]: { status: 'error', message: e instanceof Error ? e.message : t.accounts.testFailed },
      }))
    }
  }

  async function testDialogConnection() {
    if (draft.type !== 'github' && !draft.base_url.trim()) {
      setDialogProbe({ status: 'error', message: t.accounts.urlRequired })
      return
    }
    const inlineToken = tokenDirty ? draftToken.trim() : ''
    if (!editingId && !inlineToken) {
      setDialogProbe({ status: 'error', message: t.accounts.tokenRequired })
      return
    }
    setDialogProbe({ status: 'testing' })
    try {
      const res = await probeSource({
        account_id: editingId ?? (draft.id.trim() || undefined),
        type: draft.type,
        base_url: draft.type === 'github' ? undefined : draft.base_url.trim(),
        token_env: draft.token_env.trim() || undefined,
        token: inlineToken || undefined,
      })
      setDialogProbe({ status: 'ok', count: res.count, account: res.account })
      if (editingId) {
        mergeProbedAccount(editingId, res.account)
      }
    } catch (e) {
      setDialogProbe({
        status: 'error',
        message: e instanceof Error ? e.message : t.accounts.testFailed,
      })
    }
  }

  async function handleSaveDialog() {
    if (!parts) return
    setDialogErr(null)
    const id = draft.id.trim()
    if (!isValidId(id)) {
      setDialogErr(t.accounts.idInvalid)
      return
    }
    if (!editingId && parts.accounts.some(a => a.id === id)) {
      setDialogErr(t.accounts.idDuplicate)
      return
    }
    if (draft.type !== 'github' && !draft.base_url.trim()) {
      setDialogErr(t.accounts.urlRequired)
      return
    }
    const newToken = tokenDirty ? draftToken.trim() : ''
    if (!editingId && !newToken) {
      setDialogErr(t.accounts.tokenRequired)
      return
    }

    const updated: AccountConfig = {
      ...draft,
      id,
      base_url: draft.type === 'github' ? '' : draft.base_url.trim(),
    }

    const nextAccounts = editingId
      ? parts.accounts.map(a => (a.id === editingId ? updated : a))
      : [...parts.accounts, updated]

    const secrets: Record<string, string> = {}
    if (newToken) {
      secrets[accountSecret(id)] = newToken
    }

    const res = await commit({ ...parts, accounts: nextAccounts }, secrets)
    if (!res.ok) {
      setDialogErr(res.conflict ? t.common.conflictError : (res.error ?? t.common.error))
      return
    }
    setDialogOpen(false)
    if (dialogProbe.status === 'ok' && dialogProbe.account) {
      mergeProbedAccount(id, dialogProbe.account)
    }
    showBanner('success', t.common.saved)
    // Refresh live account status metadata in background
    void loadStatuses()
  }

  async function handleConfirmDelete() {
    if (!parts || !deleteId) return
    if ((linkedTasksByAccount[deleteId]?.length ?? 0) > 0) {
      return
    }
    const nextAccounts = parts.accounts.filter(a => a.id !== deleteId)
    const res = await commit({ ...parts, accounts: nextAccounts })
    setDeleteId(null)
    if (!res.ok) {
      showBanner('error', res.conflict ? t.common.conflictError : (res.error ?? t.common.error))
      return
    }
    showBanner('success', t.common.saved)
    void loadStatuses()
  }

  if (noAuth) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-bold">{t.accounts.title}</h1>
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
          <button className="underline" onClick={() => void reload()}>{t.common.retry}</button>
        </AlertDescription>
      </Alert>
    )
  }

  const canDelete = writable
  const deleteLinkedTasks = deleteId ? (linkedTasksByAccount[deleteId] ?? []) : []

  return (
    <TooltipProvider delayDuration={180}>
      <div className="space-y-6">
        {/* Header */}
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h1 className="text-2xl font-bold tracking-tight">{t.accounts.title}</h1>
            <p className="text-sm text-muted-foreground mt-1">{t.accounts.subtitle}</p>
          </div>
          <div className="flex items-center gap-2">
            <YamlExportButton getPayload={() => payload} size="sm" />
            <Button size="sm" className="gap-1.5" disabled={!writable} onClick={openAdd}>
              <Plus className="h-4 w-4" />
              {t.accounts.addAccount}
            </Button>
          </div>
        </div>

        {!writable && (
          <Alert>
            <Info className="h-4 w-4" />
            <AlertDescription>{t.common.readonlyBanner}</AlertDescription>
          </Alert>
        )}

        {banner && (
          <Alert variant={banner.kind === 'error' ? 'destructive' : 'default'}>
            {banner.kind === 'error'
              ? <AlertCircle className="h-4 w-4" />
              : <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />}
            <AlertDescription>{banner.text}</AlertDescription>
          </Alert>
        )}

        {/* Accounts table */}
        {parts.accounts.length === 0 ? (
          <Card className="border-dashed">
            <CardContent className="flex flex-col items-center justify-center py-12 text-center">
              <KeyRound className="h-10 w-10 text-muted-foreground/60 mb-3" />
              <p className="font-medium">{t.accounts.emptyTitle}</p>
              <p className="text-sm text-muted-foreground mt-1 max-w-md">{t.accounts.emptyDesc}</p>
              <Button size="sm" className="mt-4 gap-1.5" disabled={!writable} onClick={openAdd}>
                <Plus className="h-4 w-4" />
                {t.accounts.addAccount}
              </Button>
            </CardContent>
          </Card>
        ) : (
          <div className="space-y-3">
            {/* Toolbar */}
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2 flex-1 min-w-[200px]">
                <div className="relative flex-1 min-w-[200px] max-w-sm">
                  <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    value={search}
                    onChange={e => setSearch(e.target.value)}
                    placeholder={t.accounts.searchPlaceholder}
                    aria-label={t.accounts.searchPlaceholder}
                    className="pl-9 h-9"
                  />
                </div>
                <Select value={platformFilter} onValueChange={setPlatformFilter}>
                  <SelectTrigger className="w-[150px] h-9">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">{t.accounts.allPlatforms}</SelectItem>
                    <SelectItem value="github">GitHub</SelectItem>
                    <SelectItem value="gitea">Gitea</SelectItem>
                    <SelectItem value="forgejo">Forgejo</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <span className="text-xs text-muted-foreground tabular-nums">
                {interpolate(t.accounts.totalCount, { n: filteredAccounts.length })}
              </span>
            </div>

            {/* Data table */}
            <div className="rounded-lg border bg-card shadow-xs">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead className="w-16 whitespace-nowrap text-center">{t.accounts.colIndex}</TableHead>
                    <TableHead className="w-[30%] whitespace-nowrap">{t.accounts.colAccount}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.accounts.colPlatform}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.accounts.colTasks}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.accounts.colLastBackup}</TableHead>
                    <TableHead className="w-[104px] whitespace-nowrap text-right">{t.accounts.colActions}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredAccounts.length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={6} className="h-24 text-center text-muted-foreground">
                        {t.accounts.noMatch}
                      </TableCell>
                    </TableRow>
                  ) : (
                    filteredAccounts.map((a, idx) => {
                      const pState = probeMap[a.id]
                      const st = statusMap[a.id]
                      const linkedTasks = linkedTasksByAccount[a.id] ?? []
                      const hasIdentity = Boolean(st?.email || st?.username || a.name)
                      const primaryIdentity = st?.email || st?.username || a.name || a.id
                      const secondaryParts: string[] = []
                      if (st?.email && st?.username && st.email !== st.username) {
                        secondaryParts.push(`@${st.username}`)
                      }
                      if (a.type !== 'github' && a.base_url) {
                        secondaryParts.push(a.base_url.replace(/^https?:\/\//, ''))
                      }
                      const secondaryText = secondaryParts.join(' · ')

                      const isBackupFailed = st?.last_status === 'failed'
                      const isBackupPartial = st?.last_status === 'partial_failure'
                      const hasBackupError = (isBackupFailed || isBackupPartial) && Boolean(st?.last_error)

                      const testTooltip = pState?.status === 'testing'
                        ? t.accounts.testing
                        : pState?.status === 'ok'
                          ? interpolate(t.accounts.testTooltipOk, { count: pState.count ?? 0 })
                          : pState?.status === 'error'
                            ? interpolate(t.accounts.testTooltipErr, { error: pState.message ?? t.accounts.testFailed })
                            : t.accounts.testTooltipIdle

                      const taskActionPath = linkedTasks.length === 1
                        ? `/backups/${encodeURIComponent(linkedTasks[0].id)}/edit`
                        : linkedTasks.length > 1
                          ? '/backups'
                          : `/backups/new?account=${encodeURIComponent(a.id)}`

                      return (
                        <TableRow key={a.id} className="group">
                          {/* 1. Index */}
                          <TableCell className="text-center font-mono text-xs text-muted-foreground tabular-nums whitespace-nowrap">
                            {idx + 1}
                          </TableCell>

                          {/* 2. Platform icon + Account / Email */}
                          <TableCell>
                            <div className="flex items-center gap-3 min-w-0">
                              <PlatformIcon type={a.type} />
                              <div className="min-w-0">
                                <div
                                  className={`font-medium truncate ${hasIdentity ? 'text-foreground' : 'font-mono text-muted-foreground'}`}
                                  title={primaryIdentity}
                                >
                                  {primaryIdentity}
                                </div>
                                {secondaryText && (
                                  <div
                                    className="text-xs text-muted-foreground truncate max-w-[260px]"
                                    title={secondaryText}
                                  >
                                    {secondaryText}
                                  </div>
                                )}
                              </div>
                            </div>
                          </TableCell>

                          {/* 3. Platform */}
                          <TableCell className="whitespace-nowrap">
                            <Badge variant="secondary" className="text-xs font-medium whitespace-nowrap">
                              {platformLabel(a.type)}
                            </Badge>
                          </TableCell>

                          {/* 4. Linked Backup Tasks */}
                          <TableCell className="text-sm whitespace-nowrap">
                            <button
                              type="button"
                              aria-label={`${primaryIdentity}: ${linkedTasks.length > 0 ? interpolate(t.accounts.boundCount, { n: linkedTasks.length }) : t.accounts.unbound}`}
                              className={`rounded px-1 -mx-1 py-0.5 text-left font-medium hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors cursor-pointer ${
                                linkedTasks.length > 0 ? 'text-foreground/90' : 'text-muted-foreground'
                              }`}
                              onClick={() => navigate(taskActionPath)}
                            >
                              {linkedTasks.length > 0
                                ? interpolate(t.accounts.boundCount, { n: linkedTasks.length })
                                : t.accounts.unbound}
                            </button>
                          </TableCell>

                          {/* 5. Last Backup Time + Failure Hint (single line) */}
                          <TableCell className="whitespace-nowrap">
                            {!st?.last_backup_at ? (
                              <span className="text-xs text-muted-foreground">
                                {t.accounts.neverBackedUp}
                              </span>
                            ) : (isBackupFailed || isBackupPartial) ? (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <button
                                    type="button"
                                    onClick={() => {
                                      if (st.last_error) {
                                        setFailureDetail({
                                          account: primaryIdentity,
                                          error: st.last_error,
                                          time: st.last_backup_at,
                                        })
                                      }
                                    }}
                                    className="inline-flex items-center gap-2 rounded-md px-2 -mx-2 py-1 min-h-8 whitespace-nowrap hover:bg-muted/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors cursor-pointer"
                                  >
                                    <span
                                      aria-hidden="true"
                                      className={`h-2 w-2 rounded-full shrink-0 ${
                                        isBackupFailed ? 'bg-destructive' : 'bg-amber-500'
                                      }`}
                                    />
                                    <span className="text-xs font-mono tabular-nums text-foreground">
                                      {formatDateShort(st.last_backup_at)}
                                    </span>
                                    <span
                                      className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium whitespace-nowrap ${
                                        isBackupFailed
                                          ? 'bg-destructive/10 text-destructive'
                                          : 'bg-amber-500/15 text-amber-700 dark:text-amber-400'
                                      }`}
                                    >
                                      {isBackupFailed
                                        ? <AlertCircle className="h-3 w-3 shrink-0" aria-hidden="true" />
                                        : <AlertTriangle className="h-3 w-3 shrink-0" aria-hidden="true" />}
                                      <span>
                                        {isBackupFailed
                                          ? t.accounts.backupFailed
                                          : interpolate(t.accounts.backupPartial, { n: st.failed_count ?? 1 })}
                                      </span>
                                    </span>
                                  </button>
                                </TooltipTrigger>
                                {hasBackupError && (
                                  <TooltipContent side="top" className="max-w-xs break-words whitespace-normal">
                                    <p className="font-medium mb-0.5">{t.accounts.failureReasonTitle}</p>
                                    <p className="text-muted-foreground text-[11px] leading-relaxed">
                                      {translateFriendlyError(st.last_error ?? '', locale === 'zh')}
                                    </p>
                                  </TooltipContent>
                                )}
                              </Tooltip>
                            ) : (
                              <div className="flex items-center gap-2 whitespace-nowrap">
                                <span aria-hidden="true" className="h-2 w-2 rounded-full shrink-0 bg-emerald-500" />
                                <span className="text-xs font-mono tabular-nums text-foreground">
                                  {formatDateShort(st.last_backup_at)}
                                </span>
                              </div>
                            )}
                          </TableCell>

                          {/* 6. Actions: Test Connection Icon + More Menu */}
                          <TableCell className="text-right">
                            <div className="inline-flex items-center justify-end gap-1">
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    className={`h-8 w-8 transition-colors ${
                                      pState?.status === 'ok'
                                        ? 'text-emerald-600 dark:text-emerald-400 bg-emerald-500/10 hover:bg-emerald-500/20 hover:text-emerald-700 dark:hover:text-emerald-300'
                                        : pState?.status === 'error'
                                          ? 'text-destructive bg-destructive/10 hover:bg-destructive/20 hover:text-destructive'
                                          : 'text-muted-foreground hover:text-foreground'
                                    }`}
                                    disabled={pState?.status === 'testing'}
                                    aria-label={testTooltip}
                                    onClick={() => void testRow(a)}
                                  >
                                    {pState?.status === 'testing' ? (
                                      <Loader2 className="h-4 w-4 animate-spin text-primary" />
                                    ) : pState?.status === 'ok' ? (
                                      <CheckCircle2 className="h-4 w-4" />
                                    ) : pState?.status === 'error' ? (
                                      <AlertCircle className="h-4 w-4" />
                                    ) : (
                                      <PlugZap className="h-4 w-4" />
                                    )}
                                  </Button>
                                </TooltipTrigger>
                                <TooltipContent side="left" className="max-w-xs break-words">
                                  {testTooltip}
                                </TooltipContent>
                              </Tooltip>

                              <DropdownMenu>
                                <DropdownMenuTrigger asChild>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    className="h-8 w-8 text-muted-foreground hover:text-foreground"
                                    aria-label={t.accounts.moreActions}
                                  >
                                    <MoreHorizontal className="h-4 w-4" />
                                  </Button>
                                </DropdownMenuTrigger>
                                <DropdownMenuContent align="end" className="w-44">
                                  <DropdownMenuItem
                                    disabled={!writable}
                                    onSelect={() => openEdit(a)}
                                  >
                                    <Pencil className="mr-2 h-3.5 w-3.5" />
                                    {t.common.edit}
                                  </DropdownMenuItem>
                                  <DropdownMenuItem
                                    onSelect={() => navigate(taskActionPath)}
                                  >
                                    <ArrowRight className="mr-2 h-3.5 w-3.5" />
                                    {linkedTasks.length > 0 ? t.accounts.configureBackup : t.accounts.createBackupTask}
                                  </DropdownMenuItem>
                                  <DropdownMenuSeparator />
                                  <DropdownMenuItem
                                    disabled={!canDelete}
                                    className="text-destructive focus:text-destructive"
                                    onSelect={() => setDeleteId(a.id)}
                                  >
                                    <Trash2 className="mr-2 h-3.5 w-3.5" />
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

        {/* Failure detail dialog (click failure badge for full message) */}
        <Dialog open={failureDetail !== null} onOpenChange={open => { if (!open) setFailureDetail(null) }}>
          <DialogContent className="sm:max-w-lg">
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2 text-destructive">
                <AlertCircle className="h-4 w-4 shrink-0" />
                {t.accounts.failureReasonTitle}
              </DialogTitle>
              <DialogDescription>
                {failureDetail?.account}
                {failureDetail?.time ? ` · ${formatDateShort(failureDetail.time)}` : ''}
              </DialogDescription>
            </DialogHeader>
            <div className="rounded-md border border-destructive/25 bg-destructive/5 p-3 space-y-1.5 text-xs text-destructive leading-relaxed">
              <p className="font-medium break-words">
                {translateFriendlyError(failureDetail?.error ?? '', locale === 'zh')}
              </p>
              {failureDetail?.error && translateFriendlyError(failureDetail.error, locale === 'zh') !== failureDetail.error && (
                <p className="font-mono text-[11px] text-destructive/80 break-all">
                  {failureDetail.error}
                </p>
              )}
            </div>
            <DialogFooter>
              <Button variant="outline" size="sm" onClick={() => setFailureDetail(null)}>
                {t.common.close}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>

        {/* Add / Edit Account Dialog (Simplified) */}
        <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
          <DialogContent className="sm:max-w-lg">
            <DialogHeader>
              <DialogTitle>{editingId ? t.accounts.editAccount : t.accounts.addAccount}</DialogTitle>
              <DialogDescription>{t.accounts.subtitle}</DialogDescription>
            </DialogHeader>

            <div className="space-y-4">
              {dialogErr && (
                <Alert variant="destructive" className="py-2">
                  <AlertCircle className="h-4 w-4" />
                  <AlertDescription className="text-xs">{dialogErr}</AlertDescription>
                </Alert>
              )}

              <div className="grid gap-3 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="acc-id">{t.accounts.accountId}</Label>
                  <Input
                    id="acc-id"
                    value={draft.id}
                    disabled={editingId !== null}
                    onChange={e => setDraft(prev => ({ ...prev, id: e.target.value }))}
                    placeholder="my-github"
                    className="font-mono"
                  />
                  <p className="text-xs text-muted-foreground">{t.accounts.accountIdHint}</p>
                </div>

                <div className="space-y-1.5">
                  <Label>{t.accounts.platform}</Label>
                  <Select
                    value={draft.type}
                    onValueChange={v => setDraft(prev => ({
                      ...prev,
                      type: v,
                      base_url: v === 'github' ? '' : prev.base_url,
                    }))}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="github">
                        <span className="inline-flex items-center gap-2">
                          <PlatformIcon type="github" size="sm" className="h-5 w-5" />
                          GitHub
                        </span>
                      </SelectItem>
                      <SelectItem value="gitea">
                        <span className="inline-flex items-center gap-2">
                          <PlatformIcon type="gitea" size="sm" className="h-5 w-5" />
                          Gitea
                        </span>
                      </SelectItem>
                      <SelectItem value="forgejo">
                        <span className="inline-flex items-center gap-2">
                          <PlatformIcon type="forgejo" size="sm" className="h-5 w-5" />
                          Forgejo
                        </span>
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>

              {draft.type !== 'github' && (
                <div className="space-y-1.5">
                  <Label htmlFor="acc-url">{t.accounts.baseUrl}</Label>
                  <Input
                    id="acc-url"
                    value={draft.base_url}
                    onChange={e => setDraft(prev => ({ ...prev, base_url: e.target.value }))}
                    placeholder={t.accounts.baseUrlPlaceholder}
                  />
                </div>
              )}

              {/* Token section with show/hide toggle */}
              <div className="space-y-2 rounded-lg border bg-muted/30 p-3.5">
                <div className="flex items-center justify-between gap-2">
                  <Label htmlFor="acc-token">{t.accounts.tokenLabel}</Label>
                  {editingId && (
                    <TokenBadge configured={draft.token_configured} source={draft.token_source} />
                  )}
                </div>

                <div className="relative">
                  <Input
                    id="acc-token"
                    type={showToken ? 'text' : 'password'}
                    autoComplete="new-password"
                    spellCheck={false}
                    value={isMaskedPlaceholder ? MASK_SENTINEL : draftToken}
                    onFocus={e => {
                      if (isMaskedPlaceholder) {
                        e.currentTarget.select()
                      }
                    }}
                    onChange={e => {
                      const val = isMaskedPlaceholder
                        ? e.target.value.replace(/•/g, '')
                        : e.target.value
                      setTokenDirty(true)
                      setTokenLoaded(true)
                      setDraftToken(val)
                    }}
                    placeholder={t.accounts.tokenPlaceholderNew}
                    className="pr-10 font-mono text-sm"
                  />
                  <button
                    type="button"
                    disabled={revealingToken}
                    onClick={() => void handleToggleTokenVisibility()}
                    aria-label={showToken ? t.accounts.hideToken : t.accounts.showToken}
                    title={showToken ? t.accounts.hideToken : t.accounts.showToken}
                    className="absolute right-1.5 top-1/2 -translate-y-1/2 inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-40 transition-colors cursor-pointer"
                  >
                    {revealingToken ? (
                      <Loader2 className="h-4 w-4 animate-spin" />
                    ) : showToken ? (
                      <EyeOff className="h-4 w-4" />
                    ) : (
                      <Eye className="h-4 w-4" />
                    )}
                  </button>
                </div>

                <p className="text-xs text-muted-foreground">
                  {editingId && draft.token_configured && !tokenDirty
                    ? t.accounts.tokenSavedHint
                    : t.accounts.tokenNote}
                </p>

                {draft.type === 'github' && (
                  <details className="text-xs pt-1">
                    <summary className="cursor-pointer font-medium text-muted-foreground hover:text-foreground">
                      {t.accounts.tokenGuideTitle}
                    </summary>
                    <div className="mt-2 space-y-1.5 rounded-md bg-background/80 p-2.5 text-muted-foreground border">
                      <p>{t.accounts.tokenGuideText}</p>
                      <a
                        href="https://github.com/settings/personal-access-tokens/new"
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex items-center gap-1 text-primary hover:underline font-medium"
                      >
                        {t.accounts.tokenGuideLink}
                        <ExternalLink className="h-3 w-3" />
                      </a>
                    </div>
                  </details>
                )}
              </div>

              {/* Inline test feedback */}
              {dialogProbe.status === 'ok' && (
                <div className="flex items-center gap-2 rounded-md bg-emerald-500/10 px-3 py-2 text-xs text-emerald-700 dark:text-emerald-400">
                  <CheckCircle2 className="h-4 w-4 shrink-0" />
                  <span>
                    {dialogProbe.account?.username || dialogProbe.account?.email
                      ? `${dialogProbe.account.email || dialogProbe.account.username} · `
                      : ''}
                    {interpolate(t.accounts.testSuccess, { count: dialogProbe.count ?? 0 })}
                  </span>
                </div>
              )}
              {dialogProbe.status === 'error' && (
                <div className="flex items-start gap-2 rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">
                  <AlertCircle className="h-4 w-4 shrink-0 mt-0.5" />
                  <span className="break-all">{dialogProbe.message}</span>
                </div>
              )}
            </div>

            <DialogFooter className="gap-2 sm:justify-between">
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="gap-1.5"
                disabled={dialogProbe.status === 'testing'}
                onClick={() => void testDialogConnection()}
              >
                {dialogProbe.status === 'testing'
                  ? <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  : <PlugZap className="h-3.5 w-3.5" />}
                {dialogProbe.status === 'testing' ? t.accounts.testing : t.accounts.testConnection}
              </Button>
              <div className="flex gap-2 justify-end">
                <Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>
                  {t.common.cancel}
                </Button>
                <Button type="button" disabled={saving || !writable} onClick={() => void handleSaveDialog()}>
                  {saving ? t.common.saving : t.common.save}
                </Button>
              </div>
            </DialogFooter>
          </DialogContent>
        </Dialog>

        {/* Delete confirmation / Option A reference protection */}
        <AlertDialog open={deleteId !== null} onOpenChange={open => { if (!open) setDeleteId(null) }}>
          <AlertDialogContent>
            {deleteLinkedTasks.length > 0 ? (
              <>
                <AlertDialogHeader>
                  <AlertDialogTitle className="flex items-center gap-2 text-amber-700 dark:text-amber-400">
                    <AlertTriangle className="h-4 w-4 shrink-0" aria-hidden="true" />
                    {interpolate(t.accounts.cannotDeleteTitle, { id: deleteId ?? '' })}
                  </AlertDialogTitle>
                  <AlertDialogDescription>
                    {interpolate(t.accounts.cannotDeleteDesc, {
                      n: deleteLinkedTasks.length,
                      tasks: deleteLinkedTasks.map(tk => tk.name || tk.id).join('、'),
                    })}
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>{t.common.close}</AlertDialogCancel>
                  <AlertDialogAction
                    onClick={() => {
                      setDeleteId(null)
                      navigate('/backups')
                    }}
                  >
                    {t.accounts.cannotDeleteGoBackups}
                  </AlertDialogAction>
                </AlertDialogFooter>
              </>
            ) : (
              <>
                <AlertDialogHeader>
                  <AlertDialogTitle>{interpolate(t.accounts.deleteTitle, { id: deleteId ?? '' })}</AlertDialogTitle>
                  <AlertDialogDescription>{t.accounts.deleteDesc}</AlertDialogDescription>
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
              </>
            )}
          </AlertDialogContent>
        </AlertDialog>
      </div>
    </TooltipProvider>
  )
}
