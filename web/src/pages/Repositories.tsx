import { useEffect, useState, useMemo, useCallback, useRef } from 'react'
import { Link, useSearchParams } from 'react-router'
import {
  AlertCircle, Archive, ArrowRight, BookMarked, Check, CheckCircle2, Copy, Eye, FolderGit2,
  Globe, Info, Loader2, Lock, Package, RefreshCw, RotateCcw, Search, Terminal, Trash2,
} from 'lucide-react'
import {
  deleteRepos, getRepos, getStatus, ConflictApiError,
  type ReposResponse, type RepoDTO, type SourceSummary, type StatusResponse,
} from '@/lib/api'
import { translateFriendlyError } from '@/lib/logFormatter'
import { useMeta } from '@/App'
import { useI18n, interpolate } from '@/lib/i18n'
import { formatDateShort } from '@/lib/utils'
import { PlatformIcon } from '@/components/PlatformIcon'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Separator } from '@/components/ui/separator'
import { Checkbox } from '@/components/ui/checkbox'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select'
import {
  Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table'
import {
  Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle,
} from '@/components/ui/sheet'
import StatusBadge from '@/components/StatusBadge'

const STATUS_FILTERS = ['updated', 'skipped', 'empty', 'archived', 'failed'] as const
const PAGE_SIZE = 50

function shellQuote(arg: string): string {
  if (/^[a-zA-Z0-9_./:@-]+$/.test(arg)) return arg
  return `'${arg.replace(/'/g, "'\\''")}'`
}

function buildRestoreCommand(repo: RepoDTO, dataDir: string, mode: 'local' | 'ssh'): string {
  const prefix = (dataDir || '/data').replace(/\/+$/, '')
  const repoName = repo.full_name.split('/').pop() || 'restored'
  const repoPath = repo.archive_path
    ? `${prefix}/archived/${repo.archive_path}`
    : `${prefix}/repos/${repo.local_path}`
  const targetDir = shellQuote(`./${repoName}`)
  if (mode === 'ssh') {
    const sshUrl = `ssh://<user>@<server>${repoPath}`
    const quotedUrl = /^[a-zA-Z0-9_./:@<>-]+$/.test(sshUrl) ? sshUrl : `'${sshUrl.replace(/'/g, "'\\''")}'`
    return `git clone ${quotedUrl} ${targetDir}`
  }
  return `git clone ${shellQuote(repoPath)} ${targetDir}`
}

export default function Repositories() {
  const { meta } = useMeta()
  const { t, locale } = useI18n()
  const [searchParams, setSearchParams] = useSearchParams()

  const [searchInput, setSearchInput] = useState('')
  const [search, setSearch] = useState('')
  const [sourceFilter, setSourceFilter] = useState<string>(() => searchParams.get('source') || 'all')
  const [statusFilter, setStatusFilter] = useState<string>(() => {
    const raw = searchParams.get('status') || ''
    return (STATUS_FILTERS as readonly string[]).includes(raw) ? raw : 'all'
  })
  const [visibilityFilter, setVisibilityFilter] = useState<string>('all')
  const [page, setPage] = useState(1)

  // Keep filters synced when navigating via URL query params (e.g. /repos?status=failed)
  useEffect(() => {
    const qSource = searchParams.get('source') || 'all'
    const qStatusRaw = searchParams.get('status') || ''
    const qStatus = (STATUS_FILTERS as readonly string[]).includes(qStatusRaw) ? qStatusRaw : 'all'
    setSourceFilter(qSource)
    setStatusFilter(qStatus)
    setPage(1)
  }, [searchParams])

  const [data, setData] = useState<ReposResponse | null>(null)
  const [sources, setSources] = useState<SourceSummary[]>([])
  const [dataDir, setDataDir] = useState('')
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const [selectedRepo, setSelectedRepo] = useState<RepoDTO | null>(null)
  const [restoreMode, setRestoreMode] = useState<'local' | 'ssh'>('local')
  const [copiedDrawer, setCopiedDrawer] = useState(false)
  const [copiedRowKey, setCopiedRowKey] = useState<string | null>(null)

  // Selection & deletion state
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(() => new Set())
  const [deleteTargets, setDeleteTargets] = useState<{ keys: string[]; singleName?: string } | null>(null)
  const [deleteFiles, setDeleteFiles] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [banner, setBanner] = useState<{ kind: 'success' | 'error'; text: string } | null>(null)

  const drawerCopyTimerRef = useRef<number | null>(null)
  const rowCopyTimerRef = useRef<number | null>(null)
  const bannerTimerRef = useRef<number | null>(null)
  const selectAllRef = useRef<HTMLInputElement | null>(null)
  const noAuth = !meta?.auth_required

  useEffect(() => {
    return () => {
      if (drawerCopyTimerRef.current !== null) window.clearTimeout(drawerCopyTimerRef.current)
      if (rowCopyTimerRef.current !== null) window.clearTimeout(rowCopyTimerRef.current)
      if (bannerTimerRef.current !== null) window.clearTimeout(bannerTimerRef.current)
      drawerCopyTimerRef.current = null
      rowCopyTimerRef.current = null
      bannerTimerRef.current = null
    }
  }, [])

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

  // Load source metadata + data_dir once
  useEffect(() => {
    if (noAuth) return
    let cancelled = false
    async function load() {
      try {
        const s = await getStatus() as StatusResponse
        if (!cancelled && 'sources' in s) {
          setSources(s.sources)
          setDataDir(s.data_dir ?? '')
        }
      } catch { /* non-fatal enrichment */ }
    }
    void load()
    return () => { cancelled = true }
  }, [noAuth])

  // Debounce search input
  useEffect(() => {
    const id = window.setTimeout(() => {
      setSearch(searchInput)
      setPage(1)
    }, 300)
    return () => window.clearTimeout(id)
  }, [searchInput])

  const fetchRepos = useCallback(async (isManual = false) => {
    if (noAuth) {
      setLoading(false)
      return
    }
    if (isManual) setRefreshing(true)
    else setLoading(true)
    setError(null)
    try {
      const res = await getRepos({
        source: sourceFilter === 'all' ? undefined : sourceFilter,
        status: statusFilter === 'all' ? undefined : statusFilter,
        private: visibilityFilter === 'all' ? undefined : (visibilityFilter === 'private' ? 'true' : 'false'),
        q: search || undefined,
        page,
        page_size: PAGE_SIZE,
      })
      setData(res)
    } catch (e) {
      setError(e instanceof Error ? e.message : t.common.error)
    } finally {
      setLoading(false)
      setRefreshing(false)
    }
  }, [noAuth, sourceFilter, statusFilter, visibilityFilter, search, page, t.common.error])

  useEffect(() => {
    void fetchRepos(false)
  }, [fetchRepos])

  const sourceById = useMemo(
    () => new Map(sources.map(s => [s.id, s])),
    [sources],
  )

  const sourceOptions = useMemo(() => {
    const opts: { id: string; label: string; orphan: boolean }[] = []
    const seen = new Set<string>()
    for (const s of sources) {
      seen.add(s.id)
      opts.push({ id: s.id, label: s.email || s.username || s.id, orphan: false })
    }
    for (const sid of data?.available_sources ?? []) {
      if (!sid || seen.has(sid)) continue
      seen.add(sid)
      opts.push({ id: sid, label: `${sid} (${t.repos.orphanSourceTag})`, orphan: true })
    }
    return opts
  }, [sources, data?.available_sources, t.repos.orphanSourceTag])

  // Clear cross-filter selections when filter criteria change to prevent accidental deletion of hidden rows
  useEffect(() => {
    setSelectedKeys(new Set())
  }, [sourceFilter, statusFilter, visibilityFilter, search])

  const pageRepos = data?.repos ?? []
  const pageSelectedCount = useMemo(
    () => pageRepos.filter(r => selectedKeys.has(r.key)).length,
    [pageRepos, selectedKeys],
  )
  const allPageSelected = pageRepos.length > 0 && pageSelectedCount === pageRepos.length
  const somePageSelected = pageSelectedCount > 0 && !allPageSelected

  useEffect(() => {
    if (selectAllRef.current) {
      selectAllRef.current.indeterminate = somePageSelected
    }
  }, [somePageSelected])

  function toggleRowSelection(key: string) {
    setSelectedKeys(prev => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  function toggleSelectAllPage() {
    setSelectedKeys(prev => {
      const next = new Set(prev)
      if (allPageSelected) {
        for (const r of pageRepos) next.delete(r.key)
      } else {
        for (const r of pageRepos) next.add(r.key)
      }
      return next
    })
  }

  function openSingleDelete(repo: RepoDTO) {
    setDeleteFiles(false)
    setDeleteTargets({ keys: [repo.key], singleName: repo.full_name })
  }

  function openBatchDelete() {
    if (selectedKeys.size === 0) return
    setDeleteFiles(false)
    setDeleteTargets({ keys: Array.from(selectedKeys) })
  }

  async function handleConfirmDelete() {
    if (!deleteTargets || deleteTargets.keys.length === 0 || deleting) return
    setDeleting(true)
    try {
      const res = await deleteRepos(deleteTargets.keys, deleteFiles)
      const removedSet = new Set(deleteTargets.keys)
      setSelectedKeys(prev => {
        const next = new Set(prev)
        for (const k of removedSet) next.delete(k)
        return next
      })
      if (selectedRepo && removedSet.has(selectedRepo.key)) {
        setSelectedRepo(null)
      }
      setDeleteTargets(null)
      setDeleteFiles(false)

      if (res.kept_shared_files > 0) {
        showBanner('success', interpolate(t.repos.deleteSuccessKeptShared, {
          n: res.deleted,
          files: res.deleted_files,
          shared: res.kept_shared_files,
        }))
      } else if (res.deleted_files > 0) {
        showBanner('success', interpolate(t.repos.deleteSuccessWithFiles, {
          n: res.deleted,
          files: res.deleted_files,
        }))
      } else {
        showBanner('success', interpolate(t.repos.deleteSuccess, { n: res.deleted }))
      }

      // If deleting emptied the current page beyond page 1, step back one page
      if (page > 1 && pageRepos.length > 0 && pageRepos.every(r => removedSet.has(r.key))) {
        setPage(p => Math.max(1, p - 1))
      } else {
        void fetchRepos(true)
      }
    } catch (e) {
      setDeleteTargets(null)
      if (e instanceof ConflictApiError) {
        showBanner('error', t.common.conflictError)
      } else {
        showBanner('error', e instanceof Error ? e.message : t.common.error)
      }
    } finally {
      setDeleting(false)
    }
  }

  const totalPages = data ? Math.max(1, Math.ceil(data.total / data.page_size)) : 1
  const hasActiveFilters =
    sourceFilter !== 'all' ||
    statusFilter !== 'all' ||
    visibilityFilter !== 'all' ||
    searchInput.trim().length > 0

  function resetFilters() {
    setSearchInput('')
    setSearch('')
    setSourceFilter('all')
    setStatusFilter('all')
    setVisibilityFilter('all')
    setPage(1)
    if (searchParams.toString()) {
      setSearchParams({}, { replace: true })
    }
  }

  const restoreCommand = useMemo(() => {
    if (!selectedRepo) return ''
    return buildRestoreCommand(selectedRepo, dataDir, restoreMode)
  }, [selectedRepo, dataDir, restoreMode])

  async function copyDrawerRestore() {
    if (!restoreCommand) return
    try {
      await navigator.clipboard.writeText(restoreCommand)
      setCopiedDrawer(true)
      if (drawerCopyTimerRef.current !== null) window.clearTimeout(drawerCopyTimerRef.current)
      drawerCopyTimerRef.current = window.setTimeout(() => {
        drawerCopyTimerRef.current = null
        setCopiedDrawer(false)
      }, 2000)
    } catch { /* ignore */ }
  }

  async function copyRowRestore(repo: RepoDTO) {
    const cmd = buildRestoreCommand(repo, dataDir, 'local')
    try {
      await navigator.clipboard.writeText(cmd)
      setCopiedRowKey(repo.key)
      if (rowCopyTimerRef.current !== null) window.clearTimeout(rowCopyTimerRef.current)
      rowCopyTimerRef.current = window.setTimeout(() => {
        rowCopyTimerRef.current = null
        setCopiedRowKey(null)
      }, 2000)
    } catch { /* ignore */ }
  }

      if (noAuth) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-bold tracking-tight">{t.repos.title}</h1>
        <Alert variant="warning">
          <Info className="h-4 w-4" />
          <AlertDescription>{t.overview.publicModeAlert}</AlertDescription>
        </Alert>
      </div>
    )
  }

  return (
    <div className="space-y-5">
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">{t.repos.title}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t.repos.subtitle}</p>
        </div>
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          disabled={refreshing}
          onClick={() => void fetchRepos(true)}
        >
          <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} aria-hidden="true" />
          {t.repos.refresh}
        </Button>
      </div>

      {/* Feedback banner */}
      {banner && (
        <Alert variant={banner.kind === 'error' ? 'destructive' : 'default'}>
          {banner.kind === 'error'
            ? <AlertCircle className="h-4 w-4" aria-hidden="true" />
            : <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />}
          <AlertDescription>{banner.text}</AlertDescription>
        </Alert>
      )}

      {/* Filter Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2 flex-1 min-w-[220px]">
          <div className="relative flex-1 min-w-[200px] max-w-sm">
            <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Input
              value={searchInput}
              onChange={e => setSearchInput(e.target.value)}
              placeholder={t.repos.search}
              aria-label={t.repos.search}
              className="pl-9 h-9"
            />
          </div>

          <Select value={sourceFilter} onValueChange={v => { setSourceFilter(v); setPage(1) }}>
            <SelectTrigger className="w-[180px] h-9">
              <SelectValue placeholder={t.repos.sourceFilter} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t.repos.sourceFilter}: {t.repos.all}</SelectItem>
              {sourceOptions.map(s => (
                <SelectItem key={s.id} value={s.id}>
                  {s.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          <Select value={statusFilter} onValueChange={v => { setStatusFilter(v); setPage(1) }}>
            <SelectTrigger className="w-[140px] h-9">
              <SelectValue placeholder={t.repos.statusFilter} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t.repos.statusFilter}: {t.repos.all}</SelectItem>
              {STATUS_FILTERS.map(s => (
                <SelectItem key={s} value={s}>{t.status[s]}</SelectItem>
              ))}
            </SelectContent>
          </Select>

          <Select value={visibilityFilter} onValueChange={v => { setVisibilityFilter(v); setPage(1) }}>
            <SelectTrigger className="w-[130px] h-9">
              <SelectValue placeholder={t.repos.visibilityFilter} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t.repos.visibilityFilter}: {t.repos.all}</SelectItem>
              <SelectItem value="private">{t.repos.private}</SelectItem>
              <SelectItem value="public">{t.repos.public}</SelectItem>
            </SelectContent>
          </Select>

          {hasActiveFilters && (
            <Button variant="ghost" size="sm" className="h-9 gap-1 text-xs text-muted-foreground" onClick={resetFilters}>
              <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
              {t.repos.resetFilters}
            </Button>
          )}
        </div>

        {/* Count + Pagination */}
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <span role="status" aria-live="polite" className="tabular-nums whitespace-nowrap">
            {data ? interpolate(t.repos.total, { n: data.total }) : '...'}
          </span>
          {data && totalPages > 1 && (
            <div className="flex items-center gap-1.5">
              <span className="tabular-nums whitespace-nowrap">
                {interpolate(t.repos.page, { p: data.page, t: totalPages })}
              </span>
              <Button
                variant="outline"
                size="sm"
                className="h-7 px-2"
                disabled={page <= 1 || loading}
                onClick={() => setPage(p => Math.max(1, p - 1))}
              >
                ‹
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="h-7 px-2"
                disabled={page >= totalPages || loading}
                onClick={() => setPage(p => Math.min(totalPages, p + 1))}
              >
                ›
              </Button>
            </div>
          )}
        </div>
      </div>

      {/* Bulk selection bar */}
      {selectedKeys.size > 0 && (
        <div
          role="region"
          aria-label={interpolate(t.repos.selectedCount, { n: selectedKeys.size })}
          className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/25 bg-primary/5 px-3.5 py-2"
        >
          <span className="text-xs font-medium text-foreground tabular-nums">
            {interpolate(t.repos.selectedCount, { n: selectedKeys.size })}
          </span>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="h-7 text-xs"
              onClick={() => setSelectedKeys(new Set())}
            >
              {t.repos.clearSelection}
            </Button>
            <Button
              type="button"
              variant="destructive"
              size="sm"
              className="h-7 gap-1.5 text-xs"
              disabled={deleting}
              onClick={openBatchDelete}
            >
              <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
              {t.repos.batchDelete}
            </Button>
          </div>
        </div>
      )}

      {/* Table or Empty State */}
      {loading && !data ? (
        <Skeleton className="h-64 w-full rounded-lg" />
      ) : error ? (
        <Alert variant="destructive">
          <AlertCircle className="h-4 w-4" />
          <AlertDescription>
            {error}{' '}
            <button type="button" className="underline" onClick={() => void fetchRepos(true)}>
              {t.common.retry}
            </button>
          </AlertDescription>
        </Alert>
      ) : data && data.repos.length === 0 && !hasActiveFilters ? (
        <Card className="border-dashed">
          <CardContent className="flex flex-col items-center justify-center py-12 text-center">
            <div className="flex h-12 w-12 items-center justify-center rounded-xl bg-muted text-muted-foreground mb-3">
              <FolderGit2 className="h-6 w-6" aria-hidden="true" />
            </div>
            <p className="font-medium text-sm">{t.repos.emptyTitle}</p>
            <p className="text-xs text-muted-foreground mt-1 max-w-md">{t.repos.emptyDesc}</p>
            <Button asChild variant="outline" size="sm" className="mt-4 gap-1.5">
              <Link to="/backups">
                {t.nav.backups}
                <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
              </Link>
            </Button>
          </CardContent>
        </Card>
      ) : (
        <div className="rounded-lg border bg-card shadow-xs">
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead className="w-10 text-center">
                  <Checkbox
                    ref={selectAllRef}
                    checked={allPageSelected}
                    disabled={pageRepos.length === 0}
                    onChange={toggleSelectAllPage}
                    aria-label={t.repos.selectAllPage}
                  />
                </TableHead>
                <TableHead className="w-14 whitespace-nowrap text-center">{t.repos.colIndex}</TableHead>
                <TableHead className="min-w-[14rem] md:w-[32%] whitespace-nowrap">{t.repos.colName}</TableHead>
                <TableHead className="whitespace-nowrap">{t.repos.colSource}</TableHead>
                <TableHead className="whitespace-nowrap">{t.repos.colStatus}</TableHead>
                <TableHead className="whitespace-nowrap">{t.repos.colAssets}</TableHead>
                <TableHead className="whitespace-nowrap">{t.repos.colLastSuccess}</TableHead>
                <TableHead className="w-[124px] whitespace-nowrap text-right">{t.repos.colActions}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data?.repos.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={8} className="h-28 text-center">
                    <div className="flex flex-col items-center justify-center gap-2 text-muted-foreground">
                      <span className="text-sm">{t.repos.noResult}</span>
                      {hasActiveFilters && (
                        <Button variant="outline" size="sm" className="h-7 text-xs" onClick={resetFilters}>
                          {t.repos.resetFilters}
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ) : (
                data?.repos.map((r, idx) => {
                  const srcMeta = sourceById.get(r.source_id)
                  const accountDisplay = srcMeta?.email || srcMeta?.username || r.source_id
                  const srcType = srcMeta?.type || (r.host === 'github.com' ? 'github' : 'gitea')
                  const isRowCopied = copiedRowKey === r.key
                  const isRowSelected = selectedKeys.has(r.key)
                  const hasAssets = Boolean(r.wiki_path || r.lfs_fetched || r.archive_path || r.snapshot_fallback)

                  return (
                    <TableRow
                      key={r.key}
                      tabIndex={0}
                      data-state={isRowSelected ? 'selected' : undefined}
                      className="cursor-pointer group focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                      onClick={() => {
                        setRestoreMode('local')
                        setCopiedDrawer(false)
                        setSelectedRepo(r)
                      }}
                      onKeyDown={e => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault()
                          setRestoreMode('local')
                          setCopiedDrawer(false)
                          setSelectedRepo(r)
                        }
                      }}
                    >
                      <TableCell
                        className="text-center"
                        onClick={e => e.stopPropagation()}
                      >
                        <Checkbox
                          checked={isRowSelected}
                          onChange={() => toggleRowSelection(r.key)}
                          aria-label={interpolate(t.repos.selectRepo, { name: r.full_name })}
                        />
                      </TableCell>

                      <TableCell className="text-center font-mono text-xs text-muted-foreground tabular-nums whitespace-nowrap">
                        {(page - 1) * PAGE_SIZE + idx + 1}
                      </TableCell>

                      <TableCell>
                        <div className="flex items-center gap-2.5 min-w-0">
                          <PlatformIcon type={srcType} size="sm" />
                          <div className="min-w-0">
                            <div className="flex items-center gap-1.5 min-w-0">
                              <span className="font-medium text-foreground truncate" title={r.full_name}>
                                {r.full_name}
                              </span>
                              {r.private ? (
                                <Lock className="h-3 w-3 text-muted-foreground shrink-0" aria-label={t.repos.private} />
                              ) : (
                                <Globe className="h-3 w-3 text-muted-foreground/70 shrink-0" aria-label={t.repos.public} />
                              )}
                            </div>
                            {r.status === 'failed' && r.last_error && (
                              <p className="text-[11px] text-destructive truncate max-w-[300px]" title={r.last_error}>
                                {translateFriendlyError(r.last_error, locale === 'zh')}
                              </p>
                            )}
                          </div>
                        </div>
                      </TableCell>

                      <TableCell className="text-xs text-muted-foreground whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          <span>{accountDisplay}</span>
                          {r.orphan_source && (
                            <Badge variant="outline" className="text-[10px] px-1.5 py-0 h-4 font-normal text-muted-foreground border-dashed">
                              {t.repos.orphanSourceTag}
                            </Badge>
                          )}
                        </div>
                      </TableCell>

                      <TableCell className="whitespace-nowrap">
                        {r.status === 'skipped' ? (
                          <Tooltip>
                            <TooltipTrigger asChild>
                              <span tabIndex={0} className="inline-flex rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
                                <StatusBadge status={r.status} />
                              </span>
                            </TooltipTrigger>
                            <TooltipContent side="top" className="max-w-xs">
                              {t.repos.skippedHint}
                            </TooltipContent>
                          </Tooltip>
                        ) : (
                          <StatusBadge status={r.status} />
                        )}
                      </TableCell>

                      <TableCell className="whitespace-nowrap">
                        {hasAssets ? (
                          <div className="inline-flex items-center gap-1">
                            {r.wiki_path && (
                              <Badge variant="secondary" className="text-[10px] px-1.5 py-0 h-5 gap-1 font-normal">
                                <BookMarked className="h-2.5 w-2.5" aria-hidden="true" />
                                Wiki
                              </Badge>
                            )}
                            {r.lfs_fetched && (
                              <Badge variant="secondary" className="text-[10px] px-1.5 py-0 h-5 gap-1 font-normal">
                                <Package className="h-2.5 w-2.5" aria-hidden="true" />
                                LFS
                              </Badge>
                            )}
                            {r.archive_path && (
                              <Badge variant="outline" className="text-[10px] px-1.5 py-0 h-5 gap-1 font-normal text-amber-700 dark:text-amber-400 border-amber-600/60 dark:border-amber-400/50">
                                <Archive className="h-2.5 w-2.5" aria-hidden="true" />
                                {t.status.archived}
                              </Badge>
                            )}
                            {r.snapshot_fallback && (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <Badge
                                    variant="outline"
                                    tabIndex={0}
                                    className="text-[10px] px-1.5 py-0 h-5 gap-1 font-normal text-sky-700 dark:text-sky-300 border-sky-600/50 dark:border-sky-400/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                  >
                                    <Archive className="h-2.5 w-2.5" aria-hidden="true" />
                                    {t.repos.snapshotFallbackBadge}
                                  </Badge>
                                </TooltipTrigger>
                                <TooltipContent side="top" className="max-w-xs">
                                  {t.repos.snapshotFallbackNotice}
                                </TooltipContent>
                              </Tooltip>
                            )}
                          </div>
                        ) : (
                          <span className="text-xs text-muted-foreground">{t.repos.na}</span>
                        )}
                      </TableCell>

                      <TableCell className="font-mono text-xs tabular-nums text-muted-foreground whitespace-nowrap">
                        {formatDateShort(r.last_success_at)}
                      </TableCell>

                      <TableCell className="text-right whitespace-nowrap">
                        <div className="inline-flex items-center justify-end gap-1">
                          <Tooltip>
                            <TooltipTrigger asChild>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-8 w-8 text-muted-foreground hover:text-foreground"
                                aria-label={isRowCopied ? t.repos.copied : t.repos.copyClone}
                                onClick={e => {
                                  e.stopPropagation()
                                  void copyRowRestore(r)
                                }}
                              >
                                {isRowCopied
                                  ? <Check className="h-4 w-4 text-emerald-500" aria-hidden="true" />
                                  : <Copy className="h-3.5 w-3.5" aria-hidden="true" />}
                              </Button>
                            </TooltipTrigger>
                            <TooltipContent side="left">
                              {isRowCopied ? t.repos.copied : t.repos.copyClone}
                            </TooltipContent>
                          </Tooltip>

                          <Tooltip>
                            <TooltipTrigger asChild>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-8 w-8 text-muted-foreground hover:text-foreground"
                                aria-label={t.repos.viewDetail}
                                onClick={e => {
                                  e.stopPropagation()
                                  setRestoreMode('local')
                                  setCopiedDrawer(false)
                                  setSelectedRepo(r)
                                }}
                              >
                                <Eye className="h-4 w-4" aria-hidden="true" />
                              </Button>
                            </TooltipTrigger>
                            <TooltipContent side="left">{t.repos.viewDetail}</TooltipContent>
                          </Tooltip>

                          <Tooltip>
                            <TooltipTrigger asChild>
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-8 w-8 text-muted-foreground hover:text-destructive hover:bg-destructive/10"
                                aria-label={t.repos.deleteRow}
                                onClick={e => {
                                  e.stopPropagation()
                                  openSingleDelete(r)
                                }}
                              >
                                <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                              </Button>
                            </TooltipTrigger>
                            <TooltipContent side="left">{t.repos.deleteRow}</TooltipContent>
                          </Tooltip>
                        </div>
                      </TableCell>
                    </TableRow>
                  )
                })
              )}
            </TableBody>
          </Table>
        </div>
      )}

      {/* Recovery & Detail Sheet */}
      <Sheet open={!!selectedRepo} onOpenChange={open => { if (!open) setSelectedRepo(null) }}>
        <SheetContent side="right" className="overflow-y-auto w-[92vw] sm:max-w-md">
          {selectedRepo && (
            <>
              <SheetHeader>
                <SheetTitle className="flex items-center gap-2 break-all text-base">
                  {selectedRepo.private
                    ? <Lock className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                    : <Globe className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
                  {selectedRepo.full_name}
                </SheetTitle>
                <SheetDescription className="flex items-center gap-2 pt-0.5">
                  <StatusBadge status={selectedRepo.status} />
                  <span className="text-xs font-mono text-muted-foreground">{selectedRepo.host}</span>
                </SheetDescription>
              </SheetHeader>

              <div className="space-y-5 mt-5">
                {selectedRepo.status === 'skipped' && (
                  <Alert>
                    <Info className="h-4 w-4" />
                    <AlertDescription className="text-xs">
                      {t.repos.skippedHint}
                    </AlertDescription>
                  </Alert>
                )}

                {selectedRepo.snapshot_fallback && (
                  <Alert variant="warning">
                    <Archive className="h-4 w-4" aria-hidden="true" />
                    <AlertDescription className="text-xs leading-relaxed">
                      {t.repos.snapshotFallbackNotice}
                    </AlertDescription>
                  </Alert>
                )}

                {/* 1. Prominent Restore Command Card */}
                <div className="rounded-lg border bg-muted/30 p-3.5 space-y-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold flex items-center gap-1.5">
                      <Terminal className="h-3.5 w-3.5 text-primary" aria-hidden="true" />
                      {t.repos.restoreCardTitle}
                    </span>
                    <Tabs
                      value={restoreMode}
                      onValueChange={v => { setRestoreMode(v as 'local' | 'ssh'); setCopiedDrawer(false) }}
                    >
                      <TabsList className="h-7 p-0.5">
                        <TabsTrigger value="local" className="text-[11px] h-6 px-2">
                          {t.repos.restoreLocalTab}
                        </TabsTrigger>
                        <TabsTrigger value="ssh" className="text-[11px] h-6 px-2">
                          {t.repos.restoreSshTab}
                        </TabsTrigger>
                      </TabsList>
                    </Tabs>
                  </div>

                  {selectedRepo.archive_path && (
                    <p className="text-[11px] text-amber-700 dark:text-amber-400 bg-amber-500/10 border border-amber-500/25 rounded px-2 py-1.5">
                      {t.repos.restoreArchivedNotice}
                    </p>
                  )}

                  <div className="flex items-start gap-2">
                    <code className="flex-1 rounded-md border bg-background p-2.5 text-xs break-all font-mono leading-relaxed">
                      {restoreCommand}
                    </code>
                    <Button
                      variant="outline"
                      size="icon"
                      className="h-9 w-9 shrink-0"
                      onClick={() => void copyDrawerRestore()}
                      aria-label={copiedDrawer ? t.repos.copied : t.repos.copyClone}
                    >
                      {copiedDrawer
                        ? <Check className="h-4 w-4 text-emerald-500" aria-hidden="true" />
                        : <Copy className="h-4 w-4" aria-hidden="true" />}
                    </Button>
                  </div>
                  <p className="text-[11px] text-muted-foreground">{t.repos.restoreHint}</p>
                </div>

                {/* 2. Prominent Error Diagnostics (if failed) */}
                {selectedRepo.last_error && (
                  <div className="space-y-1.5">
                    <p className="text-xs font-medium text-destructive flex items-center gap-1.5">
                      <AlertCircle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      {t.repos.drField.lastError}
                    </p>
                    <div className="rounded-md border border-destructive/25 bg-destructive/5 p-3 space-y-1.5 text-xs text-destructive leading-relaxed">
                      <p className="font-medium break-words">
                        {translateFriendlyError(selectedRepo.last_error, locale === 'zh')}
                      </p>
                      {translateFriendlyError(selectedRepo.last_error, locale === 'zh') !== selectedRepo.last_error && (
                        <p className="font-mono text-[11px] text-destructive/80 break-all">
                          {selectedRepo.last_error}
                        </p>
                      )}
                    </div>
                  </div>
                )}

                <Separator />

                {/* 3. Metadata fields */}
                <div className="space-y-3 text-sm">
                  <DetailField
                    label={t.repos.colSource}
                    value={
                      sourceById.get(selectedRepo.source_id)?.email ||
                      sourceById.get(selectedRepo.source_id)?.username ||
                      selectedRepo.source_id
                    }
                  />
                  <DetailField label={t.repos.drField.host} value={selectedRepo.host} />
                  <DetailField
                    label={t.repos.drField.private}
                    value={selectedRepo.private ? t.repos.yes : t.repos.no}
                  />
                  <DetailField label={t.repos.drField.pushedAt} value={formatDateShort(selectedRepo.pushed_at)} />
                  <DetailField label={t.repos.drField.lastSuccess} value={formatDateShort(selectedRepo.last_success_at)} />
                  <DetailField label={t.repos.drField.lastFullFetch} value={formatDateShort(selectedRepo.last_full_fetch_at)} />
                  <DetailField
                    label={t.repos.drField.consecutiveFailures}
                    value={
                      selectedRepo.consecutive_failures > 0
                        ? `${selectedRepo.consecutive_failures} ${t.repos.times}`
                        : '0'
                    }
                  />
                  {selectedRepo.wiki_path && (
                    <DetailField label={t.repos.drField.wikiPath} value={selectedRepo.wiki_path} code />
                  )}
                  <DetailField
                    label={t.repos.drField.lfs}
                    value={selectedRepo.lfs_fetched ? t.repos.yes : t.repos.no}
                  />
                  {selectedRepo.archive_path && (
                    <DetailField label={t.repos.drField.archivePath} value={selectedRepo.archive_path} code />
                  )}
                </div>
              </div>
            </>
          )}
        </SheetContent>
      </Sheet>

      {/* Single / Batch Delete Confirmation */}
      <AlertDialog
        open={deleteTargets !== null}
        onOpenChange={open => {
          if (!open && !deleting) {
            setDeleteTargets(null)
            setDeleteFiles(false)
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {deleteTargets?.singleName
                ? interpolate(t.repos.deleteSingleTitle, { name: deleteTargets.singleName })
                : interpolate(t.repos.deleteBatchTitle, { n: deleteTargets?.keys.length ?? 0 })}
            </AlertDialogTitle>
            <AlertDialogDescription className="space-y-2">
              <span className="block">{t.repos.deleteDesc}</span>
              <span className="block text-xs text-muted-foreground/90">{t.repos.deleteActiveNote}</span>
            </AlertDialogDescription>
          </AlertDialogHeader>

          <label className="flex items-start gap-2.5 rounded-lg border bg-muted/30 p-3 cursor-pointer">
            <Checkbox
              checked={deleteFiles}
              disabled={deleting}
              onChange={e => setDeleteFiles(e.target.checked)}
              className="mt-0.5"
            />
            <div className="space-y-1 text-xs">
              <span className="font-medium text-foreground block">{t.repos.deleteFilesLabel}</span>
              <span className="text-muted-foreground leading-relaxed block">{t.repos.deleteFilesHint}</span>
            </div>
          </label>

          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction
              disabled={deleting}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90 gap-1.5"
              onClick={e => {
                e.preventDefault()
                void handleConfirmDelete()
              }}
            >
              {deleting && <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />}
              {deleting ? t.repos.deleting : t.common.delete}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function DetailField({ label, value, code }: { label: string; value: string; code?: boolean }) {
  return (
    <div className="flex items-start justify-between gap-4">
      <span className="text-xs text-muted-foreground shrink-0">{label}</span>
      {code ? (
        <code className="max-w-[62%] break-all rounded bg-muted px-1.5 py-0.5 text-xs font-mono">{value}</code>
      ) : (
        <span className="text-right break-all text-xs font-medium tabular-nums">{value}</span>
      )}
    </div>
  )
}
