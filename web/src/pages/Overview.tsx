import { useEffect, useState, useCallback, useRef } from 'react'
import { useLocation, useNavigate, Link } from 'react-router'
import {
  Activity, AlertCircle, AlertTriangle, ArrowRight, CheckCircle2, Clock,
  Database, HardDrive, Info, Loader2, Play, Shield, ShieldAlert,
  ShieldCheck, Terminal, Waypoints,
} from 'lucide-react'
import {
  getConfig, getRepos, getStatus, trigger,
  type ConfigResponse, type RepoDTO, type StatusResponse, type PublicStatusResponse,
  ConflictApiError, RateLimitApiError,
} from '@/lib/api'
import { translateFriendlyError } from '@/lib/logFormatter'
import { useMeta } from '@/App'
import { useI18n, interpolate } from '@/lib/i18n'
import { formatDuration, formatCountdown, formatDateShort } from '@/lib/utils'
import { PlatformIcon } from '@/components/PlatformIcon'
import { TargetProviderIcon } from '@/components/TargetProviderIcon'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Progress } from '@/components/ui/progress'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import StatusBadge from '@/components/StatusBadge'

type AnyStatus = StatusResponse | PublicStatusResponse

function isFullStatus(s: AnyStatus): s is StatusResponse {
  return 'data_dir' in s
}

export default function Overview() {
  const { meta } = useMeta()
  const { t, locale } = useI18n()
  const navigate = useNavigate()
  const location = useLocation()

  const [status, setStatus] = useState<AnyStatus | null>(null)
  const [cfg, setCfg] = useState<ConfigResponse | null>(null)
  const [failedRepos, setFailedRepos] = useState<RepoDTO[]>([])
  const [failedRepoTotal, setFailedRepoTotal] = useState(0)

  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [triggerMsg, setTriggerMsg] = useState<{ kind: 'success' | 'error'; text: string } | null>(null)
  const [triggering, setTriggering] = useState(false)
  const [countdownTick, setCountdownTick] = useState(0)

  const triggerTimerRef = useRef<number | null>(null)

  const noToken = !meta?.auth_required
  const notLoggedIn = Boolean(meta?.auth_required && !meta.authenticated)
  const canReadDetails = Boolean(meta?.auth_required && meta?.authenticated)

  useEffect(() => {
    return () => {
      if (triggerTimerRef.current !== null) {
        window.clearTimeout(triggerTimerRef.current)
      }
    }
  }, [])

  const fetchStatus = useCallback(async () => {
    if (document.hidden) return
    try {
      const s = await getStatus()
      setStatus(s)
      setError(null)
    } catch (e) {
      if ((e as { status?: number }).status !== 401) {
        setError(e instanceof Error ? e.message : t.common.error)
      }
    } finally {
      setLoading(false)
    }
  }, [t.common.error])

  // Load config (for target bindings) and failed repos summary when authenticated
  useEffect(() => {
    if (!canReadDetails) return
    let cancelled = false
    async function loadExtra() {
      try {
        const [c, fr] = await Promise.all([
          getConfig().catch(() => null),
          getRepos({ status: 'failed', page: 1, page_size: 5 }).catch(() => null),
        ])
        if (cancelled) return
        if (c) setCfg(c)
        if (fr) {
          setFailedRepos(fr.repos)
          setFailedRepoTotal(fr.total)
        }
      } catch { /* non-fatal enrichment */ }
    }
    void loadExtra()
    return () => { cancelled = true }
  }, [canReadDetails, status?.running, location.key])

  useEffect(() => {
    let disposed = false
    let timer: ReturnType<typeof setTimeout>
    const running = status?.running ?? false

    async function loop() {
      if (disposed) return
      await fetchStatus()
      if (!disposed) {
        timer = setTimeout(loop, running ? 2000 : 5000)
      }
    }
    void loop()

    function onVisibility() {
      if (!document.hidden && !disposed) {
        clearTimeout(timer)
        void loop()
      }
    }
    document.addEventListener('visibilitychange', onVisibility)

    return () => {
      disposed = true
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [status?.running])

  const nextRunAt = status && isFullStatus(status) && status.schedule?.enabled
    ? status.schedule.next_run_at
    : undefined

  useEffect(() => {
    if (!nextRunAt) return
    const id = setInterval(() => {
      if (!document.hidden) setCountdownTick(n => n + 1)
    }, 1000)
    return () => clearInterval(id)
  }, [nextRunAt])

  async function handleTrigger(mode: 'incremental' | 'full') {
    if (triggering || status?.running) return
    setTriggering(true)
    if (triggerTimerRef.current !== null) {
      window.clearTimeout(triggerTimerRef.current)
      triggerTimerRef.current = null
    }
    setTriggerMsg(null)
    try {
      await trigger(mode)
      setTriggerMsg({ kind: 'success', text: t.overview.triggerSuccess })
      void fetchStatus()
    } catch (e) {
      if (e instanceof ConflictApiError) {
        setTriggerMsg({ kind: 'error', text: `${t.overview.triggerConflict}: ${e.conflict.run_id}` })
      } else if (e instanceof RateLimitApiError) {
        setTriggerMsg({ kind: 'error', text: interpolate(t.login.rateLimited, { n: e.retryAfter }) })
      } else {
        setTriggerMsg({ kind: 'error', text: e instanceof Error ? e.message : t.common.error })
      }
    } finally {
      setTriggering(false)
      triggerTimerRef.current = window.setTimeout(() => {
        triggerTimerRef.current = null
        setTriggerMsg(null)
      }, 5000)
    }
  }

  if (loading) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-10 w-56 rounded-lg" />
        <Skeleton className="h-28 w-full rounded-lg" />
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-28 rounded-lg" />
          ))}
        </div>
        <div className="grid gap-4 lg:grid-cols-2">
          <Skeleton className="h-64 rounded-lg" />
          <Skeleton className="h-64 rounded-lg" />
        </div>
      </div>
    )
  }

  if (error) {
    return (
      <Alert variant="destructive">
        <AlertCircle className="h-4 w-4" />
        <AlertTitle>{t.common.error}</AlertTitle>
        <AlertDescription>
          {error}{' '}
          <button className="underline" onClick={() => void fetchStatus()}>
            {t.common.retry}
          </button>
        </AlertDescription>
      </Alert>
    )
  }

  const full = status && isFullStatus(status) ? status : null
  const summary = full?.summary ?? (status && 'last_run' in status ? (status.last_run?.summary ?? null) : null)
  const lastRun = full?.last_run ?? (status && 'last_run' in status ? status.last_run : null)
  const running = status?.running ?? false
  const activeRun = full?.active_run ?? null
  const repoCount = status ? status.repo_count : 0

  const pTotal = summary ? summary.total : 0
  const pCompleted = summary ? (summary.updated + summary.skipped + summary.empty + summary.failed) : 0
  const pPercent = pTotal > 0 ? Math.round((pCompleted / pTotal) * 100) : 0

  const countdownStr = nextRunAt ? formatCountdown(nextRunAt, locale) : t.overview.noSchedule
  void countdownTick

  const recentRuns = full?.recent_runs ?? []
  const healthRuns = recentRuns.slice(0, 15).reverse() // oldest -> newest left-to-right
  const successRuns = recentRuns.filter(r => r.status === 'success').length
  const healthRate = recentRuns.length > 0 ? Math.round((successRuns / recentRuns.length) * 100) : 0

  const totalTargetsCount = full?.targets.length ?? 0
  const totalAccountsCount = full?.accounts?.length ?? cfg?.accounts.length ?? 0

  const lastRunFailed = lastRun?.status === 'failed'
  const lastRunPartial = lastRun?.status === 'partial_success' || (!lastRunFailed && failedRepoTotal > 0)
  const lastRunErr = (full?.last_run?.error ?? '').trim()
  const looksLikeAuthErr = /401|403|token|auth|credential/i.test(lastRunErr)

  const targetMetaById = new Map((cfg?.targets ?? []).map(tg => [tg.id, tg]))
  const cfgSourceById = new Map((cfg?.sources ?? []).map(s => [s.id, s]))

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">{t.overview.title}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t.overview.subtitle}</p>
        </div>

        {full && (
          <div className="flex flex-wrap items-center gap-2">
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <Button
                  variant="outline"
                  size="sm"
                  className="gap-1.5"
                  disabled={running || triggering}
                >
                  <Shield className="h-3.5 w-3.5" aria-hidden="true" />
                  {t.overview.triggerFull}
                </Button>
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>{t.overview.confirmFullTitle}</AlertDialogTitle>
                  <AlertDialogDescription>{t.overview.confirmFullDesc}</AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>{t.overview.cancel}</AlertDialogCancel>
                  <AlertDialogAction onClick={() => void handleTrigger('full')}>
                    {t.overview.confirmFullAction}
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>

            <Button
              size="sm"
              className="gap-1.5"
              disabled={running || triggering}
              onClick={() => void handleTrigger('incremental')}
            >
              {running || triggering
                ? <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                : <Play className="h-3.5 w-3.5" aria-hidden="true" />}
              {running ? t.overview.triggerRunning : t.overview.triggerIncremental}
            </Button>
          </div>
        )}
      </div>

      {/* Mode / trigger alerts */}
      {noToken && (
        <Alert variant="warning">
          <Info className="h-4 w-4" />
          <AlertDescription>{t.overview.publicModeAlert}</AlertDescription>
        </Alert>
      )}

      {notLoggedIn && !noToken && (
        <Alert>
          <Info className="h-4 w-4" />
          <AlertDescription className="flex items-center gap-2">
            {t.overview.loginPrompt}
            <button
              type="button"
              className="text-primary font-medium underline"
              onClick={() => void navigate('/login?next=/')}
            >
              {t.overview.login}
            </button>
          </AlertDescription>
        </Alert>
      )}

      {triggerMsg && (
        <Alert variant={triggerMsg.kind === 'error' ? 'destructive' : 'default'}>
          {triggerMsg.kind === 'error'
            ? <AlertCircle className="h-4 w-4" />
            : <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />}
          <AlertDescription>{triggerMsg.text}</AlertDescription>
        </Alert>
      )}

      {/* Health Status Hero Banner */}
      {running ? (
        <Card className="border-blue-500/40 bg-blue-500/5">
          <CardContent className="pt-5 pb-5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-3 min-w-0">
                <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-blue-500/15 text-blue-600 dark:text-blue-400">
                  <Loader2 className="h-5 w-5 animate-spin" aria-hidden="true" />
                </div>
                <div className="min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span className="font-semibold text-base">{t.overview.running}</span>
                    {activeRun && (
                      <Badge variant="secondary" className="text-xs">
                        {activeRun.mode === 'incremental' ? t.runs.mode.incremental : t.runs.mode.full}
                      </Badge>
                    )}
                  </div>
                  {activeRun && (
                    <p className="text-xs text-muted-foreground mt-0.5 tabular-nums">
                      {t.overview.elapsed}: {formatDuration(activeRun.started_at)}
                    </p>
                  )}
                </div>
              </div>
              {full && (
                <Button variant="outline" size="sm" className="gap-1.5" asChild>
                  <Link to="/activity?tab=logs">
                    <Terminal className="h-3.5 w-3.5" aria-hidden="true" />
                    {t.overview.fixViewLogs}
                  </Link>
                </Button>
              )}
            </div>

            {pTotal === 0 ? (
              <div className="relative h-2 w-full overflow-hidden rounded-full bg-blue-200 dark:bg-blue-900/40">
                <div className="absolute inset-y-0 w-1/3 rounded-full bg-blue-500 animate-[indeterminate_1.5s_ease-in-out_infinite]" />
              </div>
            ) : (
              <div className="space-y-1.5">
                <Progress value={pPercent} className="h-2 bg-blue-200 dark:bg-blue-900/40 [&>div]:bg-blue-500" />
                <p className="text-xs text-muted-foreground tabular-nums">
                  {interpolate(t.overview.progress, { completed: pCompleted, total: pTotal })} ({pPercent}%)
                </p>
              </div>
            )}
          </CardContent>
        </Card>
      ) : lastRunFailed ? (
        <Card className="border-destructive/40 bg-destructive/5">
          <CardContent className="pt-5 pb-5 space-y-3">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="flex items-start gap-3 min-w-0">
                <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-destructive/15 text-destructive">
                  <ShieldAlert className="h-5 w-5" aria-hidden="true" />
                </div>
                <div className="min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <h2 className="font-semibold text-base text-destructive">{t.overview.healthErrTitle}</h2>
                    {lastRun && (
                      <span className="text-xs font-mono tabular-nums text-muted-foreground">
                        {formatDateShort(lastRun.finished_at ?? lastRun.started_at)}
                      </span>
                    )}
                  </div>
                  <p className="text-sm text-muted-foreground mt-0.5">{t.overview.healthErrDesc}</p>
                </div>
              </div>

              {full && (
                <div className="flex flex-wrap items-center gap-2">
                  {looksLikeAuthErr && (
                    <Button size="sm" variant="destructive" asChild>
                      <Link to="/accounts">{t.overview.fixCheckAccount}</Link>
                    </Button>
                  )}
                  <Button size="sm" variant="outline" asChild>
                    <Link to="/activity">{t.overview.fixViewActivity}</Link>
                  </Button>
                </div>
              )}
            </div>

            {lastRunErr && (
              <div className="rounded-md border border-destructive/25 bg-background/80 px-3 py-2 font-mono text-xs text-destructive break-all leading-relaxed">
                {lastRunErr}
              </div>
            )}
          </CardContent>
        </Card>
      ) : lastRunPartial ? (
        <Card className="border-amber-500/40 bg-amber-500/5">
          <CardContent className="pt-5 pb-5 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-start gap-3 min-w-0">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-amber-500/15 text-amber-600 dark:text-amber-400">
                <AlertTriangle className="h-5 w-5" aria-hidden="true" />
              </div>
              <div className="min-w-0">
                <h2 className="font-semibold text-base text-amber-700 dark:text-amber-400">
                  {t.overview.healthWarnTitle}
                </h2>
                <p className="text-sm text-muted-foreground mt-0.5">
                  {interpolate(t.overview.healthWarnDesc, {
                    failed: Math.max(failedRepoTotal, summary?.failed ?? 0),
                  })}
                </p>
              </div>
            </div>
            {full && (
              <Button size="sm" variant="outline" asChild>
                <Link to="/repos?status=failed">{t.overview.fixViewFailedRepos}</Link>
              </Button>
            )}
          </CardContent>
        </Card>
      ) : lastRun ? (
        <Card className="border-emerald-500/35 bg-emerald-500/5">
          <CardContent className="pt-5 pb-5 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3 min-w-0">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-emerald-500/15 text-emerald-600 dark:text-emerald-400">
                <ShieldCheck className="h-5 w-5" aria-hidden="true" />
              </div>
              <div className="min-w-0">
                <h2 className="font-semibold text-base text-emerald-700 dark:text-emerald-400">
                  {t.overview.healthOkTitle}
                </h2>
                <p className="text-sm text-muted-foreground mt-0.5">
                  {interpolate(t.overview.healthOkDesc, {
                    repos: repoCount,
                    time: formatDateShort(lastRun.finished_at ?? lastRun.started_at),
                  })}
                </p>
              </div>
            </div>
            {full && (
              <Button size="sm" variant="outline" asChild>
                <Link to="/repos">{t.backups.viewRepos}</Link>
              </Button>
            )}
          </CardContent>
        </Card>
      ) : full && !notLoggedIn && !noToken ? (
        <Card className="border-primary/30 bg-gradient-to-br from-card to-secondary/35">
          <CardHeader className="pb-2">
            <CardTitle className="text-base">{t.overview.quickStart.title}</CardTitle>
            <CardDescription>{t.overview.quickStart.subtitle}</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="grid gap-3 md:grid-cols-3">
              <QuickStep
                step={1}
                title={t.overview.quickStart.step1Title}
                desc={t.overview.quickStart.step1Desc}
                action={t.overview.quickStart.step1Action}
                onClick={() => void navigate('/accounts')}
              />
              <QuickStep
                step={2}
                title={t.overview.quickStart.step2Title}
                desc={t.overview.quickStart.step2Desc}
                action={t.overview.quickStart.step2Action}
                onClick={() => void navigate('/targets')}
              />
              <QuickStep
                step={3}
                title={t.overview.quickStart.step3Title}
                desc={t.overview.quickStart.step3Desc}
                action={t.overview.quickStart.step3Action}
                onClick={() => void navigate('/backups/new')}
              />
            </div>
          </CardContent>
        </Card>
      ) : null}

      {/* 4 Actionable KPI Cards */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {/* 1. Protected Repositories */}
        <button
          type="button"
          disabled={!full}
          onClick={() => void navigate(failedRepoTotal > 0 ? '/repos?status=failed' : '/repos')}
          className="text-left rounded-lg border bg-card p-4 shadow-xs hover:border-primary/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors disabled:opacity-75 disabled:cursor-default cursor-pointer"
        >
          <div className="flex items-center justify-between text-xs text-muted-foreground mb-2">
            <span>{t.overview.kpiProtected}</span>
            <Database className="h-4 w-4" aria-hidden="true" />
          </div>
          <div className="text-2xl font-bold tabular-nums">{repoCount}</div>
          <p className={`text-xs mt-1 truncate ${
            failedRepoTotal > 0 ? 'text-destructive font-medium' : 'text-muted-foreground'
          }`}>
            {failedRepoTotal > 0
              ? interpolate(t.overview.kpiProtectedSubFail, { n: failedRepoTotal })
              : repoCount > 0
                ? t.overview.kpiProtectedSubOk
                : t.overview.kpiProtectedSubEmpty}
          </p>
        </button>

        {/* 2. Recent Health (mini Uptime bars — non-nested semantics) */}
        <div className="rounded-lg border bg-card p-4 shadow-xs hover:border-primary/40 transition-colors">
          <div className="flex items-center justify-between text-xs text-muted-foreground mb-2">
            {full ? (
              <Link
                to="/activity"
                className="hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded"
              >
                {t.overview.kpiHealth}
              </Link>
            ) : (
              <span>{t.overview.kpiHealth}</span>
            )}
            <Activity className="h-4 w-4" aria-hidden="true" />
          </div>
          {healthRuns.length === 0 ? (
            <>
              <div className="text-2xl font-bold text-muted-foreground">—</div>
              <p className="text-xs text-muted-foreground mt-1">{t.overview.kpiHealthEmpty}</p>
            </>
          ) : (
            <>
              <div
                className="flex items-end gap-1 h-8 pt-1"
                aria-label={interpolate(t.overview.kpiHealthRate, { rate: healthRate, total: recentRuns.length })}
              >
                {healthRuns.map(run => {
                  const isOk = run.status === 'success'
                  const isPart = run.status === 'partial_success'
                  const barHeight = isOk ? 'h-6' : isPart ? 'h-4' : 'h-3'
                  const barColor = isOk
                    ? 'bg-emerald-600 dark:bg-emerald-500'
                    : isPart
                      ? 'bg-amber-600 dark:bg-amber-500'
                      : 'bg-destructive'
                  return (
                    <Tooltip key={run.run_id}>
                      <TooltipTrigger asChild>
                        <button
                          type="button"
                          onClick={() => void navigate('/activity')}
                          aria-label={`${t.runs.status[run.status as keyof typeof t.runs.status] ?? run.status} · ${formatDateShort(run.started_at)}`}
                          className={`flex-1 max-w-[14px] rounded-xs transition-opacity hover:opacity-80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring cursor-pointer ${barHeight} ${barColor}`}
                        />
                      </TooltipTrigger>
                      <TooltipContent side="top" className="text-xs">
                        <p className="font-medium">{t.runs.status[run.status as keyof typeof t.runs.status] ?? run.status}</p>
                        <p className="text-muted-foreground font-mono text-[11px]">{formatDateShort(run.started_at)}</p>
                      </TooltipContent>
                    </Tooltip>
                  )
                })}
              </div>
              <p className="text-xs text-muted-foreground mt-1.5 tabular-nums">
                {interpolate(t.overview.kpiHealthRate, { rate: healthRate, total: recentRuns.length })}
              </p>
            </>
          )}
        </div>

        {/* 3. Protection Topology */}
        <button
          type="button"
          disabled={!full}
          onClick={() => void navigate(totalTargetsCount === 0 ? '/targets' : '/backups')}
          className="text-left rounded-lg border bg-card p-4 shadow-xs hover:border-primary/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors disabled:opacity-75 disabled:cursor-default cursor-pointer"
        >
          <div className="flex items-center justify-between text-xs text-muted-foreground mb-2">
            <span>{t.overview.kpiTopology}</span>
            <Waypoints className="h-4 w-4" aria-hidden="true" />
          </div>
          <div className="text-lg font-bold tabular-nums leading-8 truncate">
            {interpolate(t.overview.kpiTopologyValue, {
              accounts: totalAccountsCount,
              targets: totalTargetsCount,
            })}
          </div>
          <p className="text-xs text-muted-foreground mt-1 truncate">
            {totalTargetsCount > 0 ? t.overview.kpiTopologyReady : t.overview.kpiTopologyLocalOnly}
          </p>
        </button>

        {/* 4. Next Scheduled Run */}
        <button
          type="button"
          disabled={!full}
          onClick={() => void navigate('/backups')}
          className="text-left rounded-lg border bg-card p-4 shadow-xs hover:border-primary/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors disabled:opacity-75 disabled:cursor-default cursor-pointer"
        >
          <div className="flex items-center justify-between text-xs text-muted-foreground mb-2">
            <span>{t.overview.kpiNextBackup}</span>
            <Clock className="h-4 w-4" aria-hidden="true" />
          </div>
          <div className="text-lg font-bold tabular-nums leading-8 truncate">{countdownStr}</div>
          <p className="text-xs text-muted-foreground mt-1 font-mono truncate">
            {nextRunAt
              ? interpolate(t.overview.kpiNextSub, { time: formatDateShort(nextRunAt) })
              : (full?.schedule.cron || t.overview.noSchedule)}
          </p>
        </button>
      </div>

      {/* Bottom 2 Actionable Panels */}
      {full && (
        <div className="grid gap-4 lg:grid-cols-2">
          {/* Left: Attention Items + Recent Runs Timeline */}
          <Card className="flex flex-col">
            <CardHeader className="pb-3">
              <div className="flex items-center justify-between gap-2">
                <CardTitle className="text-base">
                  {failedRepos.length > 0 ? t.overview.attentionTitle : t.overview.recentRunsTitle}
                </CardTitle>
                <Link
                  to={failedRepos.length > 0 ? '/repos?status=failed' : '/activity'}
                  className="text-xs text-primary hover:underline font-medium"
                >
                  {failedRepos.length > 0 ? t.overview.fixViewFailedRepos : t.overview.viewAllRuns}
                </Link>
              </div>
            </CardHeader>
            <CardContent className="flex-1 space-y-4">
              {failedRepos.length > 0 && (
                <div className="space-y-2">
                  {failedRepos.map(repo => (
                    <button
                      key={repo.key}
                      type="button"
                      onClick={() => void navigate('/repos?status=failed')}
                      className="w-full rounded-md border border-destructive/25 bg-destructive/5 px-3 py-2 text-left hover:bg-destructive/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors cursor-pointer"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-xs font-medium text-foreground truncate">{repo.full_name}</span>
                        <Badge variant="destructive" className="text-[10px] px-1.5 py-0 h-4 shrink-0">
                          {t.status.failed}
                        </Badge>
                      </div>
                      {repo.last_error && (
                        <p className="text-[11px] text-destructive truncate mt-1" title={repo.last_error}>
                          {translateFriendlyError(repo.last_error, locale === 'zh')}
                        </p>
                      )}
                    </button>
                  ))}
                </div>
              )}

              {/* Recent 5 runs */}
              <div className="space-y-2">
                {failedRepos.length > 0 && (
                  <div className="flex items-center justify-between pt-2 border-t">
                    <span className="text-xs font-medium text-muted-foreground">
                      {t.overview.recentRunsTitle}
                    </span>
                    <Link to="/activity" className="text-xs text-primary hover:underline">
                      {t.overview.viewAllRuns}
                    </Link>
                  </div>
                )}

                {recentRuns.length === 0 ? (
                  <p className="text-sm text-muted-foreground py-6 text-center">{t.overview.noRun}</p>
                ) : (
                  <div className="divide-y rounded-md border">
                    {recentRuns.slice(0, 5).map(run => (
                      <button
                        key={run.run_id}
                        type="button"
                        onClick={() => void navigate('/activity')}
                        className="w-full flex items-center justify-between gap-3 px-3 py-2.5 text-left hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors cursor-pointer"
                      >
                        <div className="flex items-center gap-2.5 min-w-0">
                          <StatusBadge status={run.status} />
                          <span className="text-xs font-mono tabular-nums text-foreground whitespace-nowrap">
                            {formatDateShort(run.started_at)}
                          </span>
                          <Badge variant="secondary" className="text-[10px] px-1.5 py-0 h-4 shrink-0">
                            {t.runs.mode[run.mode as 'incremental' | 'full'] ?? run.mode}
                          </Badge>
                        </div>
                        <div className="flex items-center gap-2 text-xs text-muted-foreground tabular-nums shrink-0">
                          <span>{formatDuration(run.started_at, run.finished_at)}</span>
                          {run.summary.failed > 0 && (
                            <span className="text-destructive font-medium">
                              {interpolate(t.runs.resultFailed, { n: run.summary.failed })}
                            </span>
                          )}
                        </div>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            </CardContent>
          </Card>

          {/* Right: Source Account -> Storage Targets Topology */}
          <Card className="flex flex-col">
            <CardHeader className="pb-3">
              <div className="flex items-center justify-between gap-2">
                <div>
                  <CardTitle className="text-base">{t.overview.topologyTitle}</CardTitle>
                  <CardDescription className="text-xs mt-0.5">{t.overview.topologyDesc}</CardDescription>
                </div>
                <Link to="/targets" className="text-xs text-primary hover:underline font-medium shrink-0">
                  {t.overview.quickStart.manageTargets}
                </Link>
              </div>
            </CardHeader>
            <CardContent className="flex-1 space-y-2.5">
              {full.sources.length === 0 ? (
                <div className="flex flex-col items-center justify-center gap-2.5 py-6 text-center">
                  <p className="text-sm text-muted-foreground">
                    {totalAccountsCount > 0 ? t.backups.emptyTitle : t.accounts.emptyTitle}
                  </p>
                  <Button asChild variant="outline" size="sm">
                    <Link to={totalAccountsCount > 0 ? '/backups/new' : '/accounts'}>
                      {totalAccountsCount > 0 ? t.backups.createBackup : t.overview.quickStart.step1Action}
                    </Link>
                  </Button>
                </div>
              ) : (
                full.sources.map(src => {
                  const cfgSrc = cfgSourceById.get(src.id)
                  const allBound = (cfgSrc?.targets ?? []).map(tid => {
                    const metaTg = targetMetaById.get(tid)
                    return {
                      id: tid,
                      name: metaTg?.name || tid,
                      provider: metaTg?.type ?? 'rclone',
                    }
                  })
                  const displayName = src.email || src.username || src.id

                  return (
                    <div
                      key={src.id}
                      className="flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-muted/20 p-3"
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        <PlatformIcon type={src.type} size="sm" />
                        <div className="min-w-0">
                          <div className="text-sm font-medium truncate">{displayName}</div>
                          <div className="text-xs text-muted-foreground tabular-nums">
                            {src.repo_count} {t.overview.repos}
                          </div>
                        </div>
                      </div>

                      <div className="flex items-center gap-2 flex-wrap">
                        <ArrowRight className="h-3.5 w-3.5 text-muted-foreground shrink-0" aria-hidden="true" />
                        <span className="inline-flex items-center gap-1 rounded-md border bg-background px-2 py-0.5 text-xs text-muted-foreground">
                          <HardDrive className="h-3 w-3 shrink-0" aria-hidden="true" />
                          <span>{t.backups.localOnlyShort}</span>
                        </span>
                        {allBound.length === 0 ? (
                          <Link
                            to="/targets"
                            className="text-xs text-primary hover:underline font-medium"
                          >
                            {t.overview.topologyAddTarget}
                          </Link>
                        ) : (
                          allBound.map(tg => (
                            <span
                              key={tg.id}
                              className="inline-flex items-center gap-1.5 rounded-md border bg-background px-2 py-0.5 text-xs font-medium"
                            >
                              <TargetProviderIcon
                                provider={tg.provider}
                                size="sm"
                                className="h-4 w-4 rounded-xs ring-0"
                              />
                              <span className="truncate max-w-[110px]">{tg.name}</span>
                            </span>
                          ))
                        )}
                      </div>
                    </div>
                  )
                })
              )}
            </CardContent>
          </Card>
        </div>
      )}
    </div>
  )
}

function QuickStep({
  step,
  title,
  desc,
  action,
  onClick,
  disabled,
}: {
  step: number
  title: string
  desc: string
  action: string
  onClick: () => void
  disabled?: boolean
}) {
  return (
    <div className="flex flex-col gap-2 rounded-md border bg-background/70 p-3.5">
      <div className="flex items-center gap-2">
        <span className="flex h-5 w-5 items-center justify-center rounded-full bg-primary text-xs font-bold text-primary-foreground">
          {step}
        </span>
        <span className="text-sm font-medium">{title}</span>
      </div>
      <p className="text-xs text-muted-foreground leading-relaxed">{desc}</p>
      <button
        type="button"
        className="mt-auto self-start text-xs font-medium text-primary underline-offset-2 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded disabled:opacity-50 cursor-pointer"
        onClick={onClick}
        disabled={disabled}
      >
        {action}
      </button>
    </div>
  )
}
