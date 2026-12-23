import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import {
  AlertCircle, Check, CheckCircle2, Copy, Eye, FolderGit2,
  History, KeyRound, RefreshCw, Terminal,
} from 'lucide-react'
import { getRuns, type Run, type RunsResponse } from '@/lib/api'
import { translateFriendlyError } from '@/lib/logFormatter'
import { useMeta } from '@/App'
import { useI18n, interpolate } from '@/lib/i18n'
import { formatDuration, formatDateShort } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Separator } from '@/components/ui/separator'
import {
  Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table'
import {
  Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle,
} from '@/components/ui/sheet'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import StatusBadge from '@/components/StatusBadge'

export default function Runs({ embedded = false }: { embedded?: boolean }) {
  const { meta } = useMeta()
  const { t, locale } = useI18n()
  const navigate = useNavigate()

  const [data, setData] = useState<RunsResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [filter, setFilter] = useState<'all' | 'failed'>('all')
  const [selectedRun, setSelectedRun] = useState<Run | null>(null)
  const [copiedId, setCopiedId] = useState(false)

  const copyTimerRef = useRef<number | null>(null)
  const noAuth = !meta?.auth_required

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
      }
    }
  }, [])

  const loadRuns = useCallback(async (isManual = false) => {
    if (noAuth) {
      setLoading(false)
      return
    }
    if (isManual) setRefreshing(true)
    try {
      const res = await getRuns()
      setData(res)
      setError(null)
    } catch (e) {
      setError(e instanceof Error ? e.message : t.common.error)
    } finally {
      setLoading(false)
      setRefreshing(false)
    }
  }, [noAuth, t.common.error])

  useEffect(() => {
    void loadRuns(false)
  }, [loadRuns])

  const filteredRuns = useMemo(() => {
    const list = data?.runs ?? []
    if (filter === 'failed') {
      return list.filter(r => r.status === 'failed' || r.status === 'partial_success' || r.summary.failed > 0)
    }
    return list
  }, [data?.runs, filter])

  async function handleCopyRunId(runId: string) {
    try {
      await navigator.clipboard.writeText(runId)
      setCopiedId(true)
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null
        setCopiedId(false)
      }, 2000)
    } catch { /* ignore */ }
  }

  if (noAuth) {
    return (
      <div className="space-y-4">
        {!embedded && <h1 className="text-2xl font-bold">{t.runs.title}</h1>}
        <Alert variant="warning">
          <AlertCircle className="h-4 w-4" />
          <AlertDescription>{t.overview.publicModeAlert}</AlertDescription>
        </Alert>
      </div>
    )
  }

  const issueCount = (data?.runs ?? []).filter(
    r => r.status === 'failed' || r.status === 'partial_success' || r.summary.failed > 0,
  ).length

  return (
    <div className="space-y-4">
      {!embedded && <h1 className="text-2xl font-bold tracking-tight">{t.runs.title}</h1>}

      {loading ? (
        <div className="space-y-3">
          <Skeleton className="h-9 w-72 rounded-lg" />
          <Skeleton className="h-64 w-full rounded-lg" />
        </div>
      ) : error ? (
        <Alert variant="destructive">
          <AlertCircle className="h-4 w-4" />
          <AlertDescription>
            {error}{' '}
            <button type="button" className="underline" onClick={() => void loadRuns(true)}>
              {t.common.retry}
            </button>
          </AlertDescription>
        </Alert>
      ) : !data || data.runs.length === 0 ? (
        <Card className="border-dashed">
          <CardContent className="flex flex-col items-center justify-center py-12 text-center">
            <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-muted text-muted-foreground mb-3">
              <History className="h-5 w-5" aria-hidden="true" />
            </div>
            <p className="font-medium text-sm">{t.runs.noRuns}</p>
            <p className="text-xs text-muted-foreground mt-1 max-w-md">{t.runs.noRunsDesc}</p>
          </CardContent>
        </Card>
      ) : (
        <div className="space-y-3">
          {/* Toolbar */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="inline-flex items-center rounded-lg border bg-muted/40 p-0.5" role="group" aria-label={t.runs.title}>
              <button
                type="button"
                aria-pressed={filter === 'all'}
                onClick={() => setFilter('all')}
                className={`rounded-md px-3 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring cursor-pointer ${
                  filter === 'all'
                    ? 'bg-background text-foreground shadow-xs'
                    : 'text-muted-foreground hover:text-foreground'
                }`}
              >
                {t.runs.filterAll}
              </button>
              <button
                type="button"
                aria-pressed={filter === 'failed'}
                onClick={() => setFilter('failed')}
                className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring cursor-pointer ${
                  filter === 'failed'
                    ? 'bg-background text-foreground shadow-xs'
                    : 'text-muted-foreground hover:text-foreground'
                }`}
              >
                <span>{t.runs.filterFailed}</span>
                {issueCount > 0 && (
                  <span className="rounded-full bg-destructive/15 px-1.5 py-0 text-[10px] text-destructive tabular-nums">
                    {issueCount}
                  </span>
                )}
              </button>
            </div>

            <div className="flex items-center gap-2.5">
              <span className="text-xs text-muted-foreground tabular-nums">
                {interpolate(t.runs.totalCount, { n: filteredRuns.length })}
              </span>
              <Button
                variant="outline"
                size="sm"
                className="h-8 gap-1.5"
                disabled={refreshing}
                onClick={() => void loadRuns(true)}
              >
                <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} aria-hidden="true" />
                {t.runs.refresh}
              </Button>
            </div>
          </div>

          {/* 6-column Runs Table */}
          <div className="rounded-lg border bg-card shadow-xs">
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="w-16 whitespace-nowrap text-center">{t.runs.colIndex}</TableHead>
                  <TableHead className="whitespace-nowrap">{t.runs.colTime}</TableHead>
                  <TableHead className="whitespace-nowrap">{t.runs.colStatus}</TableHead>
                  <TableHead className="whitespace-nowrap">{t.runs.colDuration}</TableHead>
                  <TableHead className="min-w-[12rem] md:w-[36%] whitespace-nowrap">{t.runs.colResult}</TableHead>
                  <TableHead className="w-[72px] whitespace-nowrap text-right">{t.runs.colActions}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filteredRuns.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} className="h-24 text-center text-muted-foreground">
                      {t.runs.noMatch}
                    </TableCell>
                  </TableRow>
                ) : (
                  filteredRuns.map((run, idx) => {
                    const hasCounts = run.summary.total > 0 || run.summary.updated > 0 || run.summary.failed > 0
                    return (
                      <TableRow
                        key={run.run_id}
                        tabIndex={0}
                        className="cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                        onClick={() => setSelectedRun(run)}
                        onKeyDown={e => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault()
                            setSelectedRun(run)
                          }
                        }}
                      >
                        <TableCell className="text-center font-mono text-xs text-muted-foreground tabular-nums whitespace-nowrap">
                          {idx + 1}
                        </TableCell>

                        <TableCell className="whitespace-nowrap">
                          <div className="flex items-center gap-2">
                            <span className="font-mono text-xs font-medium tabular-nums text-foreground">
                              {formatDateShort(run.started_at)}
                            </span>
                            <Badge variant="secondary" className="text-[11px] font-normal">
                              {t.runs.mode[run.mode as 'incremental' | 'full'] ?? run.mode}
                            </Badge>
                          </div>
                        </TableCell>

                        <TableCell className="whitespace-nowrap">
                          <StatusBadge status={run.status} />
                        </TableCell>

                        <TableCell className="font-mono text-xs text-muted-foreground tabular-nums whitespace-nowrap">
                          {formatDuration(run.started_at, run.finished_at)}
                        </TableCell>

                        <TableCell>
                          {hasCounts ? (
                            <div className="flex items-center gap-2 flex-wrap text-xs tabular-nums">
                              {run.summary.updated > 0 && (
                                <span className="font-medium text-emerald-700 dark:text-emerald-400">
                                  {interpolate(t.runs.resultUpdated, { n: run.summary.updated })}
                                </span>
                              )}
                              {run.summary.skipped > 0 && (
                                <span className="text-muted-foreground">
                                  {interpolate(t.runs.resultSkipped, { n: run.summary.skipped })}
                                </span>
                              )}
                              {run.summary.failed > 0 && (
                                <span className="font-medium text-destructive">
                                  {interpolate(t.runs.resultFailed, { n: run.summary.failed })}
                                </span>
                              )}
                              {run.summary.updated === 0 && run.summary.skipped === 0 && run.summary.failed === 0 && (
                                <span className="text-muted-foreground">{t.runs.resultZero}</span>
                              )}
                            </div>
                          ) : run.error ? (
                            <p className="text-xs text-destructive truncate max-w-[320px]" title={run.error}>
                              {translateFriendlyError(run.error, locale === 'zh')}
                            </p>
                          ) : (
                            <span className="text-xs text-muted-foreground">{t.runs.resultZero}</span>
                          )}
                        </TableCell>

                        <TableCell className="text-right whitespace-nowrap">
                          <Tooltip>
                            <TooltipTrigger asChild>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-8 w-8 text-muted-foreground hover:text-foreground"
                                aria-label={t.runs.viewDetail}
                                onClick={e => {
                                  e.stopPropagation()
                                  setSelectedRun(run)
                                }}
                              >
                                <Eye className="h-4 w-4" />
                              </Button>
                            </TooltipTrigger>
                            <TooltipContent side="left">{t.runs.viewDetail}</TooltipContent>
                          </Tooltip>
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

      {/* Run Detail Sheet */}
      <Sheet open={selectedRun !== null} onOpenChange={open => { if (!open) setSelectedRun(null) }}>
        <SheetContent side="right" className="overflow-y-auto w-full sm:max-w-md">
          {selectedRun && (
            <>
              <SheetHeader>
                <SheetTitle className="flex items-center gap-2 flex-wrap">
                  <span>{t.runs.drawerTitle}</span>
                  <StatusBadge status={selectedRun.status} />
                </SheetTitle>
                <SheetDescription className="flex items-center gap-2 font-mono text-xs">
                  <span>{formatDateShort(selectedRun.started_at)}</span>
                  <span>·</span>
                  <span>{t.runs.mode[selectedRun.mode as 'incremental' | 'full'] ?? selectedRun.mode}</span>
                  <span>·</span>
                  <span>{formatDuration(selectedRun.started_at, selectedRun.finished_at)}</span>
                </SheetDescription>
              </SheetHeader>

              <div className="space-y-5 mt-5">
                {/* 4-cell localized summary */}
                <div className="grid grid-cols-2 gap-2.5">
                  <StatBox label={t.runs.statTotal} value={selectedRun.summary.total} />
                  <StatBox
                    label={t.runs.statUpdated}
                    value={selectedRun.summary.updated}
                    accent={selectedRun.summary.updated > 0 ? 'text-emerald-600 dark:text-emerald-400' : undefined}
                  />
                  <StatBox
                    label={t.runs.statSkipped}
                    value={selectedRun.summary.skipped}
                    sub={selectedRun.summary.empty > 0 ? interpolate(t.overview.empty, { n: selectedRun.summary.empty }) : undefined}
                  />
                  <StatBox
                    label={t.runs.statFailed}
                    value={selectedRun.summary.failed}
                    accent={selectedRun.summary.failed > 0 ? 'text-destructive' : undefined}
                  />
                </div>

                {/* Error details */}
                {selectedRun.error ? (
                  <div className="space-y-2">
                    <p className="text-xs font-medium text-destructive flex items-center gap-1.5">
                      <AlertCircle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      {t.runs.error}
                    </p>
                    <div className="rounded-md border border-destructive/25 bg-destructive/5 p-3 space-y-1.5 text-xs text-destructive leading-relaxed">
                      <p className="font-medium break-words">
                        {translateFriendlyError(selectedRun.error, locale === 'zh')}
                      </p>
                      {translateFriendlyError(selectedRun.error, locale === 'zh') !== selectedRun.error && (
                        <p className="font-mono text-[11px] text-destructive/80 break-all">
                          {selectedRun.error}
                        </p>
                      )}
                    </div>
                  </div>
                ) : (
                  <div className="flex items-center gap-2 rounded-md border border-emerald-500/25 bg-emerald-500/5 px-3 py-2.5 text-xs text-emerald-700 dark:text-emerald-400">
                    <CheckCircle2 className="h-4 w-4 shrink-0" aria-hidden="true" />
                    <span>{t.runs.noError}</span>
                  </div>
                )}

                {/* Contextual actions */}
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    size="sm"
                    className="gap-1.5"
                    onClick={() => {
                      setSelectedRun(null)
                      void navigate('/activity?tab=logs')
                    }}
                  >
                    <Terminal className="h-3.5 w-3.5" aria-hidden="true" />
                    {t.runs.openLiveLogs}
                  </Button>
                  {selectedRun.summary.failed > 0 && (
                    <Button
                      variant="outline"
                      size="sm"
                      className="gap-1.5"
                      onClick={() => {
                        setSelectedRun(null)
                        void navigate('/repos?status=failed')
                      }}
                    >
                      <FolderGit2 className="h-3.5 w-3.5" aria-hidden="true" />
                      {t.runs.inspectRepos}
                    </Button>
                  )}
                  {selectedRun.error && /401|403|token|auth/i.test(selectedRun.error) && (
                    <Button
                      variant="outline"
                      size="sm"
                      className="gap-1.5"
                      onClick={() => {
                        setSelectedRun(null)
                        void navigate('/accounts')
                      }}
                    >
                      <KeyRound className="h-3.5 w-3.5" aria-hidden="true" />
                      {t.runs.checkAccounts}
                    </Button>
                  )}
                </div>

                <Separator />

                {/* Technical Run ID tucked at bottom */}
                <div className="flex items-center justify-between gap-2 text-xs">
                  <span className="text-muted-foreground shrink-0">{t.runs.runIdLabel}</span>
                  <div className="flex items-center gap-1.5 min-w-0">
                    <code className="font-mono text-[11px] text-muted-foreground truncate">
                      {selectedRun.run_id}
                    </code>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="h-6 w-6 shrink-0"
                      aria-label={t.runs.copyRunId}
                      onClick={() => void handleCopyRunId(selectedRun.run_id)}
                    >
                      {copiedId
                        ? <Check className="h-3.5 w-3.5 text-emerald-500" />
                        : <Copy className="h-3.5 w-3.5" />}
                    </Button>
                  </div>
                </div>
              </div>
            </>
          )}
        </SheetContent>
      </Sheet>
    </div>
  )
}

function StatBox({ label, value, accent, sub }: { label: string; value: number; accent?: string; sub?: string }) {
  return (
    <div className="rounded-lg border bg-muted/20 p-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className={`text-xl font-bold tabular-nums mt-0.5 ${accent ?? 'text-foreground'}`}>{value}</p>
      {sub && <p className="text-[11px] text-muted-foreground mt-0.5">{sub}</p>}
    </div>
  )
}
