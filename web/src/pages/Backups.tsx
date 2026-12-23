import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import {
  AlertCircle, AlertTriangle, CheckCircle2, Clock, FolderGit2,
  HardDrive, Info, Layers, Loader2, MoreHorizontal, Pencil,
  Play, Plus, Search, ShieldCheck, SlidersHorizontal, Trash2,
} from 'lucide-react'
import {
  getStatus, trigger, ConflictApiError, RateLimitApiError,
  type BackupConfig, type HeartbeatConfig, type NotificationsConfig,
  type ScheduleConfig, type SourceConfig, type SourceSummary, type StatusResponse,
} from '@/lib/api'
import { useI18n, interpolate } from '@/lib/i18n'
import { translateFriendlyError } from '@/lib/logFormatter'
import { formatDateShort } from '@/lib/utils'
import { useConfigState, formatCronHuman } from '@/lib/configUtils'
import { PlatformIcon } from '@/components/PlatformIcon'
import { TargetProviderIcon } from '@/components/TargetProviderIcon'
import { YamlExportButton } from '@/components/YamlExportSheet'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Separator } from '@/components/ui/separator'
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
  Tabs, TabsContent, TabsList, TabsTrigger,
} from '@/components/ui/tabs'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '@/components/ui/alert-dialog'

interface BoundTargetChip {
  id: string
  name: string
  provider: string
}

export default function Backups() {
  const { t, locale } = useI18n()
  const navigate = useNavigate()
  const {
    noAuth, loading, error, writable, parts, payload, saving, reload, commit,
  } = useConfigState()

  const [statusMap, setStatusMap] = useState<Record<string, SourceSummary>>({})
  const [accountStatusMap, setAccountStatusMap] = useState<Record<string, SourceSummary>>({})

  const [banner, setBanner] = useState<{ kind: 'success' | 'error'; text: string } | null>(null)
  const [triggeringId, setTriggeringId] = useState<string | null>(null)
  const [deleteId, setDeleteId] = useState<string | null>(null)
  const [search, setSearch] = useState('')
  const [statusFilter, setStatusFilter] = useState<'all' | 'ok' | 'failed' | 'never'>('all')

  // Failure detail modal
  const [failureDetail, setFailureDetail] = useState<{ task: string; error: string; time?: string } | null>(null)

  // Global Policy, Local Store & Alerts dialog state
  const [schedOpen, setSchedOpen] = useState(false)
  const [schedDraft, setSchedDraft] = useState<ScheduleConfig | null>(null)
  const [backupDraft, setBackupDraft] = useState<BackupConfig | null>(null)
  const [hbDraft, setHbDraft] = useState<HeartbeatConfig | null>(null)
  const [notifDraft, setNotifDraft] = useState<NotificationsConfig | null>(null)
  const [schedErr, setSchedErr] = useState<string | null>(null)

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
      if ('sources' in s && Array.isArray(s.sources)) {
        const next: Record<string, SourceSummary> = {}
        for (const item of s.sources) {
          next[item.id] = item
        }
        setStatusMap(next)
      }
      if ('accounts' in s && Array.isArray(s.accounts)) {
        const nextAcct: Record<string, SourceSummary> = {}
        for (const item of s.accounts) {
          nextAcct[item.id] = item
        }
        setAccountStatusMap(nextAcct)
      }
    } catch { /* non-fatal enrichment */ }
  }, [noAuth])

  useEffect(() => {
    void loadStatuses()
  }, [loadStatuses])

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

  function openScheduleDialog() {
    if (!parts) return
    setSchedDraft({ ...parts.schedule })
    setBackupDraft({ ...parts.backup })
    setHbDraft({ ...parts.heartbeat })
    setNotifDraft({ webhook: { ...parts.notifications.webhook } })
    setSchedErr(null)
    setSchedOpen(true)
  }

  async function saveScheduleDialog() {
    if (!parts || !schedDraft || !backupDraft || !hbDraft || !notifDraft) return
    setSchedErr(null)
    const res = await commit({
      ...parts,
      schedule: schedDraft,
      backup: backupDraft,
      heartbeat: hbDraft,
      notifications: notifDraft,
    })
    if (!res.ok) {
      setSchedErr(res.conflict ? t.common.conflictError : (res.error ?? t.common.error))
      return
    }
    setSchedOpen(false)
    showBanner('success', t.common.saved)
  }

  async function handleRunNow(sourceId: string) {
    setTriggeringId(sourceId)
    try {
      await trigger('incremental')
      showBanner('success', t.backups.runTriggered)
    } catch (e) {
      if (e instanceof ConflictApiError) {
        showBanner('error', `${t.overview.triggerConflict}: ${e.conflict.run_id}`)
      } else if (e instanceof RateLimitApiError) {
        showBanner('error', interpolate(t.login.rateLimited, { n: e.retryAfter }))
      } else {
        showBanner('error', e instanceof Error ? e.message : t.common.error)
      }
    } finally {
      setTriggeringId(null)
    }
  }

  async function handleConfirmDelete() {
    if (!parts || !deleteId) return
    const nextSources = parts.sources.filter(s => s.id !== deleteId)
    const res = await commit({ ...parts, sources: nextSources })
    setDeleteId(null)
    if (!res.ok) {
      showBanner('error', res.conflict ? t.common.conflictError : (res.error ?? t.common.error))
      return
    }
    showBanner('success', t.common.saved)
    void loadStatuses()
  }

  const targetById = useMemo(
    () => new Map((parts?.targets ?? []).map(tg => [tg.id, tg])),
    [parts?.targets],
  )

  const accountById = useMemo(
    () => new Map((parts?.accounts ?? []).map(a => [a.id, a])),
    [parts?.accounts],
  )

  const getBoundTargets = useCallback((s: SourceConfig): BoundTargetChip[] => {
    return s.targets.map(tid => {
      const tg = targetById.get(tid)
      return {
        id: tid,
        name: tg?.name || tid,
        provider: tg?.type ?? 'rclone',
      }
    })
  }, [targetById])

  const filteredSources = useMemo(() => {
    const list = parts?.sources ?? []
    const q = search.trim().toLowerCase()
    return list.filter(s => {
      const st = statusMap[s.id]
      const isFailed = st?.last_status === 'failed' || st?.last_status === 'partial_failure'
      const hasRun = Boolean(st?.last_backup_at)

      if (statusFilter === 'ok' && (!hasRun || isFailed)) return false
      if (statusFilter === 'failed' && !isFailed) return false
      if (statusFilter === 'never' && hasRun) return false

      if (!q) return true
      const acctId = s.account_id || s.id
      const acct = accountById.get(acctId)
      const acctSt = accountStatusMap[acctId]
      const bound = getBoundTargets(s)
      return (
        s.id.toLowerCase().includes(q) ||
        (s.name?.toLowerCase().includes(q) ?? false) ||
        acctId.toLowerCase().includes(q) ||
        (acct?.name?.toLowerCase().includes(q) ?? false) ||
        (st?.username?.toLowerCase().includes(q) ?? false) ||
        (st?.email?.toLowerCase().includes(q) ?? false) ||
        (acctSt?.username?.toLowerCase().includes(q) ?? false) ||
        (acctSt?.email?.toLowerCase().includes(q) ?? false) ||
        bound.some(tg => tg.name.toLowerCase().includes(q))
      )
    })
  }, [parts?.sources, statusMap, accountStatusMap, accountById, statusFilter, search, getBoundTargets])

  if (noAuth) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-bold">{t.backups.title}</h1>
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
  const isSafePreset = parts.backup.max_concurrency <= 1 && parts.backup.skip_unchanged
  const humanSchedule = parts.schedule.enabled
    ? formatCronHuman(parts.schedule.cron, locale)
    : t.backups.schedulePaused

  return (
    <TooltipProvider delayDuration={180}>
      <div className="space-y-6">
        {/* Header */}
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h1 className="text-2xl font-bold tracking-tight">{t.backups.title}</h1>
            <p className="text-sm text-muted-foreground mt-1">{t.backups.subtitle}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <YamlExportButton getPayload={() => payload} size="sm" />
            <Button variant="outline" size="sm" className="gap-1.5" onClick={openScheduleDialog}>
              <SlidersHorizontal className="h-3.5 w-3.5" />
              {t.backups.editScheduleBtn}
            </Button>
            <Button size="sm" className="gap-1.5" onClick={() => void navigate('/backups/new')}>
              <Plus className="h-4 w-4" />
              {t.backups.createBackup}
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

        {/* Empty State OR 6-column Table */}
        {parts.sources.length === 0 ? (
          <Card className="border-dashed">
            <CardContent className="flex flex-col items-center justify-center py-12 text-center">
              <div className="flex h-12 w-12 items-center justify-center rounded-xl bg-primary/10 text-primary mb-4">
                <Layers className="h-6 w-6" aria-hidden="true" />
              </div>
              <p className="font-medium">{t.backups.emptyTitle}</p>
              <p className="text-sm text-muted-foreground mt-1 max-w-md">{t.backups.emptyDesc}</p>
              <Button size="sm" className="mt-4 gap-1.5" onClick={() => void navigate('/backups/new')}>
                <Plus className="h-4 w-4" />
                {t.backups.createBackup}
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
                    placeholder={t.backups.searchPlaceholder}
                    aria-label={t.backups.searchPlaceholder}
                    className="pl-9 h-9"
                  />
                </div>
                <Select
                  value={statusFilter}
                  onValueChange={v => setStatusFilter(v as 'all' | 'ok' | 'failed' | 'never')}
                >
                  <SelectTrigger className="w-[140px] h-9">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">{t.backups.statusAll}</SelectItem>
                    <SelectItem value="ok">{t.backups.statusOk}</SelectItem>
                    <SelectItem value="failed">{t.backups.statusFailed}</SelectItem>
                    <SelectItem value="never">{t.backups.statusNever}</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="flex items-center gap-3 text-xs text-muted-foreground">
                <button
                  type="button"
                  onClick={openScheduleDialog}
                  aria-label={`${t.backups.editScheduleBtn}: ${humanSchedule}`}
                  className="inline-flex items-center gap-1.5 rounded-full border bg-muted/40 px-2.5 py-1 text-xs text-muted-foreground hover:text-foreground hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors cursor-pointer whitespace-nowrap"
                >
                  <Clock className="h-3 w-3 shrink-0" aria-hidden="true" />
                  <span>{humanSchedule}</span>
                  {isSafePreset && (
                    <>
                      <span aria-hidden="true">·</span>
                      <ShieldCheck className="h-3 w-3 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                      <span>{t.backups.safeModeTag}</span>
                    </>
                  )}
                </button>
                <span className="tabular-nums whitespace-nowrap">
                  {interpolate(t.backups.totalCount, { n: filteredSources.length })}
                </span>
              </div>
            </div>

            {/* 6-column Data Table */}
            <div className="rounded-lg border bg-card shadow-xs">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead className="w-16 whitespace-nowrap text-center">{t.backups.colIndex}</TableHead>
                    <TableHead className="w-[30%] whitespace-nowrap">{t.backups.colTask}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.backups.colTargets}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.backups.colSchedule}</TableHead>
                    <TableHead className="whitespace-nowrap">{t.backups.colLastRun}</TableHead>
                    <TableHead className="w-[104px] whitespace-nowrap text-right">{t.backups.colActions}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredSources.length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={6} className="h-24 text-center text-muted-foreground">
                        {t.backups.noMatch}
                      </TableCell>
                    </TableRow>
                  ) : (
                    filteredSources.map((s, idx) => {
                      const st = statusMap[s.id]
                      const acctId = s.account_id || s.id
                      const acct = accountById.get(acctId)
                      const acctSt = accountStatusMap[acctId]
                      const accountIdentity = st?.email || st?.username || acctSt?.email || acctSt?.username || acct?.name || acctId
                      const primaryName = s.name || (s.id !== acctId ? s.id : accountIdentity)
                      const showAccountBadge = Boolean(accountIdentity && accountIdentity !== primaryName)

                      const scopeSummary = s.include.length > 0
                        ? interpolate(t.backups.selectedRepos, { n: s.include.length })
                        : s.exclude.length > 0
                          ? interpolate(t.backups.allReposExcl, { n: s.exclude.length })
                          : t.backups.allRepos

                      const extraAssets: string[] = ['Git']
                      if (s.include_wikis) extraAssets.push('Wiki')
                      if (s.include_lfs) extraAssets.push('LFS')
                      if (s.type === 'github' && s.include_gists) extraAssets.push('Gists')
                      if (s.type === 'github' && s.include_starred) extraAssets.push('Starred')
                      const taskSubtitle = showAccountBadge
                        ? `${accountIdentity} · ${scopeSummary} · ${extraAssets.join(' / ')}`
                        : `${scopeSummary} · ${extraAssets.join(' / ')}`

                      const boundTargets = getBoundTargets(s)
                      const visibleTargets = boundTargets.slice(0, 2)
                      const extraTargets = boundTargets.slice(2)

                      const isFailed = st?.last_status === 'failed'
                      const isPartial = st?.last_status === 'partial_failure'
                      const hasError = (isFailed || isPartial) && Boolean(st?.last_error)

                      return (
                        <TableRow key={s.id} className="group">
                          {/* 1. Index */}
                          <TableCell className="text-center font-mono text-xs text-muted-foreground tabular-nums whitespace-nowrap">
                            {idx + 1}
                          </TableCell>

                          {/* 2. Task: Platform Icon + Account/Task Name + Scope & Assets */}
                          <TableCell>
                            <div className="flex items-center gap-3 min-w-0">
                              <PlatformIcon type={s.type} />
                              <div className="min-w-0">
                                <button
                                  type="button"
                                  onClick={() => void navigate(`/backups/${encodeURIComponent(s.id)}/edit`)}
                                  className="font-medium text-foreground hover:text-primary hover:underline truncate block max-w-[260px] text-left rounded focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring cursor-pointer"
                                  title={primaryName}
                                >
                                  {primaryName}
                                </button>
                                <div
                                  className="text-xs text-muted-foreground truncate max-w-[280px]"
                                  title={taskSubtitle}
                                >
                                  {taskSubtitle}
                                </div>
                              </div>
                            </div>
                          </TableCell>

                          {/* 3. Storage Targets */}
                          <TableCell className="whitespace-nowrap">
                            {boundTargets.length === 0 ? (
                              <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                                <HardDrive className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                                <span>{t.backups.localOnlyShort}</span>
                              </span>
                            ) : (
                              <div className="flex items-center gap-1.5 flex-nowrap">
                                {visibleTargets.map(tg => (
                                  <span
                                    key={tg.id}
                                    className="inline-flex items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-0.5 text-xs font-medium text-foreground max-w-[140px]"
                                    title={tg.name}
                                  >
                                    <TargetProviderIcon
                                      provider={tg.provider}
                                      size="sm"
                                      className="h-4 w-4 rounded-xs ring-0"
                                    />
                                    <span className="truncate">{tg.name}</span>
                                  </span>
                                ))}
                                {extraTargets.length > 0 && (
                                  <Tooltip>
                                    <TooltipTrigger asChild>
                                      <Badge
                                        variant="secondary"
                                        tabIndex={0}
                                        className="text-[11px] px-1.5 py-0 h-5 cursor-default focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                      >
                                        +{extraTargets.length}
                                      </Badge>
                                    </TooltipTrigger>
                                    <TooltipContent side="top">
                                      <p className="text-xs">{extraTargets.map(x => x.name).join(' · ')}</p>
                                    </TooltipContent>
                                  </Tooltip>
                                )}
                              </div>
                            )}
                          </TableCell>

                          {/* 4. Schedule */}
                          <TableCell className="whitespace-nowrap">
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <span className="inline-flex items-center gap-2 text-xs text-foreground cursor-default">
                                  <span
                                    aria-hidden="true"
                                    className={`h-2 w-2 rounded-full shrink-0 ${
                                      parts.schedule.enabled ? 'bg-emerald-500' : 'bg-muted-foreground/40'
                                    }`}
                                  />
                                  <span className={parts.schedule.enabled ? 'font-medium' : 'text-muted-foreground'}>
                                    {humanSchedule}
                                  </span>
                                </span>
                              </TooltipTrigger>
                              <TooltipContent side="top">
                                <span className="font-mono text-[11px]">
                                  {interpolate(t.backups.cronTooltip, { cron: parts.schedule.cron })}
                                </span>
                              </TooltipContent>
                            </Tooltip>
                          </TableCell>

                          {/* 5. Last Run (single line, matching Accounts.tsx) */}
                          <TableCell className="whitespace-nowrap">
                            {!st?.last_backup_at ? (
                              <span className="text-xs text-muted-foreground">
                                {t.backups.neverRun}
                              </span>
                            ) : (isFailed || isPartial) ? (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <button
                                    type="button"
                                    aria-haspopup="dialog"
                                    onClick={() => {
                                      if (st.last_error) {
                                        setFailureDetail({
                                          task: primaryName,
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
                                        isFailed ? 'bg-destructive' : 'bg-amber-500'
                                      }`}
                                    />
                                    <span className="text-xs font-mono tabular-nums text-foreground">
                                      {formatDateShort(st.last_backup_at)}
                                    </span>
                                    <span
                                      className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium whitespace-nowrap ${
                                        isFailed
                                          ? 'bg-destructive/10 text-destructive'
                                          : 'bg-amber-500/15 text-amber-700 dark:text-amber-400'
                                      }`}
                                    >
                                      {isFailed
                                        ? <AlertCircle className="h-3 w-3 shrink-0" aria-hidden="true" />
                                        : <AlertTriangle className="h-3 w-3 shrink-0" aria-hidden="true" />}
                                      <span>
                                        {isFailed
                                          ? t.accounts.backupFailed
                                          : interpolate(t.accounts.backupPartial, { n: st.failed_count ?? 1 })}
                                      </span>
                                    </span>
                                  </button>
                                </TooltipTrigger>
                                {hasError && (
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

                          {/* 6. Actions: Run Now Icon + More Menu */}
                          <TableCell className="text-right whitespace-nowrap">
                            <div className="inline-flex items-center justify-end gap-1">
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    className="h-8 w-8 text-muted-foreground hover:text-primary"
                                    disabled={triggeringId !== null}
                                    aria-label={t.backups.runNowTooltip}
                                    onClick={() => void handleRunNow(s.id)}
                                  >
                                    {triggeringId === s.id ? (
                                      <Loader2 className="h-4 w-4 animate-spin text-primary" />
                                    ) : (
                                      <Play className="h-4 w-4" />
                                    )}
                                  </Button>
                                </TooltipTrigger>
                                <TooltipContent side="left">
                                  {triggeringId === s.id ? t.backups.running : t.backups.runNowTooltip}
                                </TooltipContent>
                              </Tooltip>

                              <DropdownMenu>
                                <DropdownMenuTrigger asChild>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    className="h-8 w-8 text-muted-foreground hover:text-foreground"
                                    aria-label={t.backups.moreActions}
                                  >
                                    <MoreHorizontal className="h-4 w-4" />
                                  </Button>
                                </DropdownMenuTrigger>
                                <DropdownMenuContent align="end" className="w-44">
                                  <DropdownMenuItem
                                    onSelect={() => void navigate(`/backups/${encodeURIComponent(s.id)}/edit`)}
                                  >
                                    <Pencil className="mr-2 h-3.5 w-3.5" />
                                    {t.common.edit}
                                  </DropdownMenuItem>
                                  <DropdownMenuItem
                                    onSelect={() => void navigate(`/repos?source=${encodeURIComponent(s.id)}`)}
                                  >
                                    <FolderGit2 className="mr-2 h-3.5 w-3.5" />
                                    {t.backups.viewRepos}
                                  </DropdownMenuItem>
                                  <DropdownMenuSeparator />
                                  <DropdownMenuItem
                                    disabled={!canDelete}
                                    className="text-destructive focus:text-destructive"
                                    onSelect={() => setDeleteId(s.id)}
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

        {/* Failure detail dialog */}
        <Dialog open={failureDetail !== null} onOpenChange={open => { if (!open) setFailureDetail(null) }}>
          <DialogContent className="sm:max-w-lg">
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2 text-destructive">
                <AlertCircle className="h-4 w-4 shrink-0" />
                {t.accounts.failureReasonTitle}
              </DialogTitle>
              <DialogDescription>
                {failureDetail?.task}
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

        {/* Global Policy, Local Store & Alerts Dialog (3-Tab) */}
        <Dialog open={schedOpen} onOpenChange={setSchedOpen}>
          <DialogContent className="sm:max-w-xl max-h-[85vh] overflow-y-auto">
            <DialogHeader>
              <DialogTitle>{t.backups.scheduleDialogTitle}</DialogTitle>
              <DialogDescription>{t.backups.scheduleDialogDesc}</DialogDescription>
            </DialogHeader>

            {schedDraft && backupDraft && hbDraft && notifDraft && (
              <div className="space-y-4">
                {schedErr && (
                  <Alert variant="destructive" className="py-2">
                    <AlertCircle className="h-4 w-4" />
                    <AlertDescription className="text-xs">{schedErr}</AlertDescription>
                  </Alert>
                )}

                <Tabs defaultValue="schedule" className="w-full">
                  <TabsList className="grid w-full grid-cols-3">
                    <TabsTrigger value="schedule">{t.backups.tabSchedule}</TabsTrigger>
                    <TabsTrigger value="local">{t.backups.tabLocalStore}</TabsTrigger>
                    <TabsTrigger value="alerts">{t.backups.tabAlerts}</TabsTrigger>
                  </TabsList>

                  {/* Tab 1: Schedule & Rate-Limit Safety */}
                  <TabsContent value="schedule" className="space-y-4 pt-3">
                    <div className="space-y-3">
                      <div className="flex flex-wrap gap-5">
                        <label className="flex items-center gap-2 cursor-pointer text-sm">
                          <Switch
                            checked={schedDraft.enabled}
                            onChange={e => setSchedDraft({ ...schedDraft, enabled: (e.target as HTMLInputElement).checked })}
                          />
                          {t.backups.enableSchedule}
                        </label>
                        <label className="flex items-center gap-2 cursor-pointer text-sm">
                          <Switch
                            checked={schedDraft.run_on_startup}
                            onChange={e => setSchedDraft({ ...schedDraft, run_on_startup: (e.target as HTMLInputElement).checked })}
                          />
                          {t.backups.runOnStartup}
                        </label>
                      </div>

                      <div className="space-y-2">
                        <Label>{t.backups.cronPresets}</Label>
                        <div className="flex flex-wrap gap-2">
                          {[
                            { cron: '0 3 * * *', label: t.backups.presetDaily },
                            { cron: '0 3 */3 * *', label: t.backups.preset3Days },
                            { cron: '0 3 * * 0', label: t.backups.presetWeekly },
                          ].map(p => (
                            <Button
                              key={p.cron}
                              type="button"
                              size="sm"
                              variant={schedDraft.cron === p.cron ? 'default' : 'outline'}
                              onClick={() => setSchedDraft({ ...schedDraft, cron: p.cron })}
                            >
                              {p.label}
                            </Button>
                          ))}
                        </div>
                      </div>

                      <div className="space-y-1.5">
                        <Label htmlFor="g-cron">{t.backups.cronLabel}</Label>
                        <Input
                          id="g-cron"
                          value={schedDraft.cron}
                          onChange={e => setSchedDraft({ ...schedDraft, cron: e.target.value })}
                          className="font-mono"
                        />
                      </div>
                    </div>

                    <Separator />

                    <div className="space-y-3">
                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-muted/30 p-3">
                        <p className="text-xs text-muted-foreground">{t.backups.safePresetDesc}</p>
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          onClick={() => setBackupDraft({
                            ...backupDraft,
                            max_concurrency: 1,
                            request_interval: '2s',
                            skip_unchanged: true,
                            force_refresh_every: '168h',
                          })}
                        >
                          {t.backups.safePresetBtn}
                        </Button>
                      </div>

                      <div className="grid gap-3 sm:grid-cols-2">
                        <div className="space-y-1.5">
                          <Label htmlFor="g-conc">{t.backups.maxConcurrency}</Label>
                          <Input
                            id="g-conc"
                            type="number"
                            min={1}
                            max={5}
                            value={backupDraft.max_concurrency}
                            onChange={e => setBackupDraft({
                              ...backupDraft,
                              max_concurrency: Math.min(5, Math.max(1, Number(e.target.value) || 1)),
                            })}
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="g-interval">{t.backups.requestInterval}</Label>
                          <Input
                            id="g-interval"
                            value={backupDraft.request_interval}
                            onChange={e => setBackupDraft({ ...backupDraft, request_interval: e.target.value })}
                            className="font-mono"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="g-refresh">{t.backups.forceRefreshEvery}</Label>
                          <Input
                            id="g-refresh"
                            value={backupDraft.force_refresh_every}
                            onChange={e => setBackupDraft({ ...backupDraft, force_refresh_every: e.target.value })}
                            className="font-mono"
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="g-timeout">{t.backups.repoTimeout}</Label>
                          <Input
                            id="g-timeout"
                            value={backupDraft.repo_timeout}
                            onChange={e => setBackupDraft({ ...backupDraft, repo_timeout: e.target.value })}
                            className="font-mono"
                          />
                        </div>
                      </div>

                      <label className="flex items-center gap-2 cursor-pointer text-sm">
                        <Switch
                          checked={backupDraft.skip_unchanged}
                          onChange={e => setBackupDraft({ ...backupDraft, skip_unchanged: (e.target as HTMLInputElement).checked })}
                        />
                        {t.backups.skipUnchanged}
                      </label>
                    </div>
                  </TabsContent>

                  {/* Tab 2: Local Canonical Store & Self-Healing */}
                  <TabsContent value="local" className="space-y-4 pt-3">
                    <div className="space-y-1.5">
                      <Label>{t.targets.dataDir}</Label>
                      <Input value={backupDraft.data_dir} disabled readOnly className="font-mono text-xs" />
                      <p className="text-xs text-muted-foreground">{t.targets.dataDirHint}</p>
                    </div>

                    <div className="space-y-1.5">
                      <Label>{t.targets.orphanRepos}</Label>
                      <Select
                        value={backupDraft.orphan_repos || 'archive'}
                        onValueChange={v => setBackupDraft({ ...backupDraft, orphan_repos: v })}
                      >
                        <SelectTrigger><SelectValue /></SelectTrigger>
                        <SelectContent>
                          <SelectItem value="archive">{t.targets.orphanArchive}</SelectItem>
                          <SelectItem value="keep">{t.targets.orphanKeep}</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>

                    <div className="grid gap-3 sm:grid-cols-2">
                      <div className="space-y-1.5">
                        <Label htmlFor="g-min-disk">{t.targets.minFreeDiskMB}</Label>
                        <Input
                          id="g-min-disk"
                          type="number"
                          min={0}
                          value={backupDraft.min_free_disk_mb}
                          onChange={e => setBackupDraft({ ...backupDraft, min_free_disk_mb: Math.max(0, Number(e.target.value) || 0) })}
                        />
                      </div>
                      <div className="space-y-1.5">
                        <Label htmlFor="g-repair-fail">{t.targets.repairAfterFailures}</Label>
                        <Input
                          id="g-repair-fail"
                          type="number"
                          min={0}
                          value={backupDraft.repair_after_failures}
                          onChange={e => setBackupDraft({ ...backupDraft, repair_after_failures: Math.max(0, Number(e.target.value) || 0) })}
                        />
                      </div>
                    </div>

                    <div className="space-y-2.5 pt-1">
                      <label className="flex items-center gap-2.5 cursor-pointer text-sm">
                        <Switch
                          checked={backupDraft.verify_on_full}
                          onChange={e => setBackupDraft({ ...backupDraft, verify_on_full: (e.target as HTMLInputElement).checked })}
                        />
                        <span>{t.targets.verifyOnFull}</span>
                      </label>
                      <label className="flex items-center gap-2.5 cursor-pointer text-sm">
                        <Switch
                          checked={backupDraft.prune_refs}
                          onChange={e => setBackupDraft({ ...backupDraft, prune_refs: (e.target as HTMLInputElement).checked })}
                        />
                        <span>{t.targets.pruneRefs}</span>
                      </label>
                    </div>
                  </TabsContent>

                  {/* Tab 3: Heartbeat & Webhook Alerts */}
                  <TabsContent value="alerts" className="space-y-3 pt-3">
                    <div className="space-y-1.5">
                      <Label htmlFor="g-hb">{t.backups.heartbeatUrl}</Label>
                      <Input
                        id="g-hb"
                        value={hbDraft.url}
                        onChange={e => setHbDraft({ ...hbDraft, url: e.target.value })}
                        placeholder="https://hc-ping.com/..."
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="g-hbf">{t.backups.heartbeatFailureUrl}</Label>
                      <Input
                        id="g-hbf"
                        value={hbDraft.failure_url}
                        onChange={e => setHbDraft({ ...hbDraft, failure_url: e.target.value })}
                      />
                    </div>
                    <div className="flex flex-wrap gap-5 pt-1">
                      <label className="flex items-center gap-2 cursor-pointer text-sm">
                        <Switch
                          checked={notifDraft.webhook.enabled}
                          onChange={e => setNotifDraft({ webhook: { ...notifDraft.webhook, enabled: (e.target as HTMLInputElement).checked } })}
                        />
                        {t.backups.webhookEnabled}
                      </label>
                      <label className="flex items-center gap-2 cursor-pointer text-sm">
                        <Switch
                          checked={notifDraft.webhook.on_failure_only}
                          onChange={e => setNotifDraft({ webhook: { ...notifDraft.webhook, on_failure_only: (e.target as HTMLInputElement).checked } })}
                        />
                        {t.backups.webhookOnFailureOnly}
                      </label>
                    </div>
                    {notifDraft.webhook.enabled && (
                      <div className="space-y-1.5">
                        <Label htmlFor="g-wh">{t.backups.webhookUrl}</Label>
                        <Input
                          id="g-wh"
                          value={notifDraft.webhook.url}
                          onChange={e => setNotifDraft({ webhook: { ...notifDraft.webhook, url: e.target.value } })}
                          placeholder="https://hooks.example.com/..."
                        />
                      </div>
                    )}
                  </TabsContent>
                </Tabs>
              </div>
            )}

            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setSchedOpen(false)}>
                {t.common.cancel}
              </Button>
              <Button type="button" disabled={saving || !writable} onClick={() => void saveScheduleDialog()}>
                {saving ? t.common.saving : t.common.save}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>

        {/* Delete confirmation */}
        <AlertDialog open={deleteId !== null} onOpenChange={open => { if (!open) setDeleteId(null) }}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{interpolate(t.backups.deleteTitle, { id: deleteId ?? '' })}</AlertDialogTitle>
              <AlertDialogDescription>{t.backups.deleteDesc}</AlertDialogDescription>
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
