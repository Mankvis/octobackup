import { useEffect, useRef, useState, useCallback, useMemo } from 'react'
import { Link } from 'react-router'
import {
  ArrowDown, Check, Copy, Download, Info, Pause, Play,
  Search, Terminal, Trash2,
} from 'lucide-react'
import { getLogs, type LogEntry } from '@/lib/api'
import { formatFriendlyLog, type FriendlyLogItem, type LogTone } from '@/lib/logFormatter'
import { useMeta } from '@/App'
import { useI18n, interpolate } from '@/lib/i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

type LogFilterPreset = 'all' | 'issues' | 'debug'
type LogViewMode = 'friendly' | 'raw'

const LEVEL_BADGE_STYLES: Record<string, string> = {
  DEBUG: 'bg-zinc-800 text-zinc-300 border-zinc-700',
  INFO:  'bg-sky-500/15 text-sky-300 border-sky-500/30',
  WARN:  'bg-amber-500/20 text-amber-300 border-amber-500/40',
  ERROR: 'bg-red-500/20 text-red-300 border-red-500/40',
}

const FRIENDLY_BADGE_STYLES: Record<LogTone, string> = {
  info:     'bg-sky-500/10 text-sky-700 dark:text-sky-300 border-sky-500/25',
  progress: 'bg-blue-500/10 text-blue-700 dark:text-blue-300 border-blue-500/25',
  success:  'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border-emerald-500/25',
  muted:    'bg-muted text-muted-foreground border-border',
  warn:     'bg-amber-500/15 text-amber-800 dark:text-amber-300 border-amber-500/30',
  error:    'bg-destructive/10 text-destructive border-destructive/25',
}

const FRIENDLY_ROW_STYLES: Record<LogTone, string> = {
  info:     'border-l-2 border-transparent hover:bg-muted/40',
  progress: 'border-l-2 border-blue-500/60 hover:bg-muted/40',
  success:  'border-l-2 border-emerald-500/70 hover:bg-muted/40',
  muted:    'border-l-2 border-transparent hover:bg-muted/40',
  warn:     'border-l-2 border-amber-500 bg-amber-500/5 hover:bg-amber-500/10',
  error:    'border-l-2 border-destructive bg-destructive/5 hover:bg-destructive/10',
}

function formatLogTime(iso: string): string {
  try {
    const d = new Date(iso)
    if (isNaN(d.getTime())) return iso.slice(11, 19)
    return d.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' })
  } catch {
    return iso
  }
}

function formatEntryPlain(e: LogEntry): string {
  const attrs = e.attrs
    ? Object.entries(e.attrs).map(([k, v]) => `${k}=${String(v)}`).join(' ')
    : ''
  return `${e.time} [${e.level}] ${e.msg}${attrs ? ' ' + attrs : ''}`
}

function formatFriendlyPlain(e: LogEntry, f: FriendlyLogItem): string {
  const progress = f.progress ? ` (${f.progress})` : ''
  const detail = f.detail ? ` — ${f.detail}` : ''
  return `${formatLogTime(e.time)} [${f.badge}]${progress} ${f.title}${detail}`
}

export default function Logs({ embedded = false }: { embedded?: boolean }) {
  const { meta } = useMeta()
  const { t, locale } = useI18n()
  const metaLoading = meta === null
  const noAuth = meta !== null && !meta.auth_required

  const [entries, setEntries] = useState<LogEntry[]>([])
  const [truncated, setTruncated] = useState(false)
  const [paused, setPaused] = useState(false)
  const [preset, setPreset] = useState<LogFilterPreset>('all')
  const [viewMode, setViewMode] = useState<LogViewMode>('friendly')
  const [keyword, setKeyword] = useState('')
  const [autoScroll, setAutoScroll] = useState(true)
  const [copied, setCopied] = useState(false)

  const containerRef = useRef<HTMLDivElement>(null)
  const bottomRef = useRef<HTMLDivElement>(null)
  const nextSeqRef = useRef(0)
  const pausedRef = useRef(false)
  const inFlightRef = useRef(false)
  const genRef = useRef(0)
  const copyTimerRef = useRef<number | null>(null)

  useEffect(() => { pausedRef.current = paused }, [paused])
  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
    }
  }, [])

  const serverLevel = preset === 'debug' ? 'DEBUG' : undefined

  const fetchLogs = useCallback(async () => {
    if (metaLoading || noAuth || pausedRef.current || document.hidden || inFlightRef.current) return
    const gen = genRef.current
    inFlightRef.current = true
    try {
      const res = await getLogs({
        since: nextSeqRef.current,
        level: serverLevel,
        limit: 200,
      })
      if (gen !== genRef.current) return
      if (res.entries.length > 0) {
        nextSeqRef.current = Math.max(nextSeqRef.current, res.next_seq)
        setEntries(prev => {
          const seen = new Set(prev.map(e => e.seq))
          const fresh = res.entries.filter(e => !seen.has(e.seq))
          if (fresh.length === 0) return prev
          return [...prev, ...fresh].slice(-2000)
        })
      }
      setTruncated(res.truncated)
    } catch { /* ignore transient poll errors */ } finally {
      if (gen === genRef.current) {
        inFlightRef.current = false
      }
    }
  }, [metaLoading, noAuth, serverLevel])

  useEffect(() => {
    if (metaLoading || noAuth) return
    let timer: ReturnType<typeof setTimeout>
    let cancelled = false

    async function loop() {
      if (cancelled) return
      await fetchLogs()
      if (!cancelled) timer = setTimeout(loop, 2000)
    }

    void loop()

    function onVisibility() {
      if (!document.hidden && !cancelled) {
        clearTimeout(timer)
        void loop()
      }
    }
    document.addEventListener('visibilitychange', onVisibility)

    return () => {
      cancelled = true
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [metaLoading, noAuth, fetchLogs])

  const decorated = useMemo(
    () => entries.map(entry => ({ entry, friendly: formatFriendlyLog(entry, locale) })),
    [entries, locale],
  )

  const filtered = useMemo(() => {
    const kw = keyword.trim().toLowerCase()
    return decorated.filter(({ entry: e, friendly }) => {
      if (preset === 'issues' && e.level !== 'WARN' && e.level !== 'ERROR') {
        return false
      }
      if (!kw) return true
      const friendlyMatch =
        friendly.title.toLowerCase().includes(kw) ||
        friendly.badge.toLowerCase().includes(kw) ||
        (friendly.detail?.toLowerCase().includes(kw) ?? false)
      if (friendlyMatch) return true
      const msgMatch = e.msg.toLowerCase().includes(kw)
      const attrMatch = Object.entries(e.attrs ?? {}).some(([k, v]) =>
        k.toLowerCase().includes(kw) || String(v).toLowerCase().includes(kw),
      )
      return msgMatch || attrMatch
    })
  }, [decorated, preset, keyword])

  useEffect(() => {
    if (autoScroll && bottomRef.current) {
      bottomRef.current.scrollIntoView({ behavior: 'smooth' })
    }
  }, [filtered.length, autoScroll])

  function handlePresetChange(next: LogFilterPreset) {
    if (next === preset) return
    const needsRefetch = (preset === 'debug') !== (next === 'debug')
    setPreset(next)
    if (needsRefetch) {
      genRef.current += 1
      inFlightRef.current = false
      nextSeqRef.current = 0
      setEntries([])
      setTruncated(false)
    }
  }

  function handleScroll() {
    const el = containerRef.current
    if (!el) return
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 60
    setAutoScroll(atBottom)
  }

  function scrollToBottom() {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' })
    setAutoScroll(true)
  }

  function clearView() {
    setEntries([])
    setTruncated(false)
  }

  async function copyLogs() {
    if (filtered.length === 0) return
    try {
      const lines = viewMode === 'friendly'
        ? filtered.map(({ entry, friendly }) => formatFriendlyPlain(entry, friendly))
        : filtered.map(({ entry }) => formatEntryPlain(entry))
      await navigator.clipboard.writeText(lines.join('\n'))
      setCopied(true)
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null
        setCopied(false)
      }, 2000)
    } catch { /* ignore */ }
  }

  function downloadLogs() {
    if (filtered.length === 0) return
    const lines = viewMode === 'friendly'
      ? filtered.map(({ entry, friendly }) => formatFriendlyPlain(entry, friendly))
      : filtered.map(({ entry }) => formatEntryPlain(entry))
    const text = lines.join('\n') + '\n'
    const blob = new Blob([text], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `octobackup-logs-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.log`
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(url)
  }

  const issueCount = useMemo(
    () => entries.filter(e => e.level === 'WARN' || e.level === 'ERROR').length,
    [entries],
  )

  if (metaLoading) {
    return null
  }

  if (noAuth) {
    return (
      <div className="space-y-4">
        {!embedded && <h1 className="text-2xl font-bold">{t.logs.title}</h1>}
        <Alert variant="warning">
          <Info className="h-4 w-4" />
          <AlertDescription>{t.logs.noAuthAlert}</AlertDescription>
        </Alert>
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-3">
      {!embedded && <h1 className="text-2xl font-bold tracking-tight">{t.logs.title}</h1>}

      {truncated && (
        <Alert variant="info">
          <Info className="h-4 w-4" />
          <AlertDescription>{t.logs.truncatedAlert}</AlertDescription>
        </Alert>
      )}

      {/* Friendly Toolbar */}
      <div className="flex flex-wrap items-center gap-2">
        {/* Segmented level filter */}
        <div
          className="inline-flex items-center rounded-lg border bg-muted/40 p-0.5"
          role="group"
          aria-label={t.logs.levelFilter}
        >
          {([
            { id: 'all', label: t.logs.levelAll },
            { id: 'issues', label: t.logs.levelIssues, count: issueCount },
            { id: 'debug', label: t.logs.levelDebug },
          ] as { id: LogFilterPreset; label: string; count?: number }[]).map(opt => (
            <button
              key={opt.id}
              type="button"
              aria-pressed={preset === opt.id}
              onClick={() => handlePresetChange(opt.id)}
              className={`inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring cursor-pointer whitespace-nowrap ${
                preset === opt.id
                  ? 'bg-background text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              <span>{opt.label}</span>
              {typeof opt.count === 'number' && opt.count > 0 && (
                <span className="rounded-full bg-destructive/15 px-1.5 py-0 text-[10px] text-destructive tabular-nums">
                  {opt.count}
                </span>
              )}
            </button>
          ))}
        </div>

        {/* View mode toggle: Friendly vs Raw */}
        <div
          className="inline-flex items-center rounded-lg border bg-muted/40 p-0.5"
          role="group"
          aria-label={t.logs.viewModeLabel}
        >
          {([
            { id: 'friendly', label: t.logs.viewFriendly },
            { id: 'raw', label: t.logs.viewRaw },
          ] as { id: LogViewMode; label: string }[]).map(opt => (
            <button
              key={opt.id}
              type="button"
              aria-pressed={viewMode === opt.id}
              onClick={() => setViewMode(opt.id)}
              className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring cursor-pointer whitespace-nowrap ${
                viewMode === opt.id
                  ? 'bg-background text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              {opt.label}
            </button>
          ))}
        </div>

        {/* Keyword search */}
        <div className="relative flex-1 min-w-[180px] max-w-xs">
          <Search className="absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input
            value={keyword}
            onChange={e => setKeyword(e.target.value)}
            placeholder={t.logs.keywordFilter}
            aria-label={t.logs.keywordFilter}
            className="pl-8 h-8 text-xs"
          />
        </div>

        {/* Live indicator + compact actions */}
        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          <span
            role="status"
            aria-atomic="true"
            className="inline-flex items-center gap-1.5 rounded-full border bg-muted/40 px-2.5 py-1 text-[11px] text-muted-foreground whitespace-nowrap"
          >
            <span
              aria-hidden="true"
              className={`h-2 w-2 rounded-full ${
                paused ? 'bg-amber-500' : 'bg-emerald-500 animate-pulse'
              }`}
            />
            <span>{paused ? t.logs.livePaused : t.logs.liveConnected}</span>
          </span>

          <span className="hidden sm:inline text-xs text-muted-foreground tabular-nums px-1">
            {interpolate(t.logs.lineCount, { shown: filtered.length, total: entries.length })}
          </span>

          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                className="h-8 w-8"
                aria-label={paused ? t.logs.resume : t.logs.pause}
                onClick={() => setPaused(p => !p)}
              >
                {paused ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
              </Button>
            </TooltipTrigger>
            <TooltipContent>{paused ? t.logs.resume : t.logs.pause}</TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                className="h-8 w-8"
                disabled={filtered.length === 0}
                aria-label={t.logs.copyAll}
                onClick={() => void copyLogs()}
              >
                {copied ? <Check className="h-3.5 w-3.5 text-emerald-500" /> : <Copy className="h-3.5 w-3.5" />}
              </Button>
            </TooltipTrigger>
            <TooltipContent>{copied ? t.logs.copiedLogs : t.logs.copyAll}</TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                className="h-8 w-8"
                disabled={filtered.length === 0}
                aria-label={t.logs.downloadLogs}
                onClick={downloadLogs}
              >
                <Download className="h-3.5 w-3.5" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{t.logs.downloadLogs}</TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                className="h-8 w-8"
                disabled={entries.length === 0}
                aria-label={t.logs.clear}
                onClick={clearView}
              >
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{t.logs.clear}</TooltipContent>
          </Tooltip>
        </div>
      </div>

      {/* Log viewer: clean readable card in Friendly mode, dark console in Raw mode */}
      <div
        className={`relative rounded-lg border shadow-xs overflow-hidden ${
          viewMode === 'raw' ? 'bg-zinc-950 text-zinc-100' : 'bg-card text-foreground'
        }`}
      >
        <div
          ref={containerRef}
          onScroll={handleScroll}
          role="log"
          aria-live="off"
          aria-label={t.logs.title}
          className={`h-[58vh] min-h-[340px] overflow-y-auto ${
            viewMode === 'raw' ? 'font-mono text-xs leading-6' : 'font-sans text-sm'
          }`}
        >
          {entries.length === 0 ? (
            <div className="flex h-full flex-col items-center justify-center p-8 text-center">
              <div
                className={`flex h-11 w-11 items-center justify-center rounded-xl border mb-3 ${
                  viewMode === 'raw'
                    ? 'bg-zinc-900 border-zinc-800 text-zinc-400'
                    : 'bg-muted/60 border-border text-muted-foreground'
                }`}
              >
                <Terminal className="h-5 w-5" aria-hidden="true" />
              </div>
              <p className={`text-sm font-sans font-medium ${viewMode === 'raw' ? 'text-zinc-200' : 'text-foreground'}`}>
                {t.logs.empty}
              </p>
              <p className={`text-xs font-sans mt-1 max-w-md ${viewMode === 'raw' ? 'text-zinc-400' : 'text-muted-foreground'}`}>
                {t.logs.emptyDesc}
              </p>
              <Button variant="secondary" size="sm" asChild className="mt-4 font-sans">
                <Link to="/backups">{t.nav.backups}</Link>
              </Button>
            </div>
          ) : filtered.length === 0 ? (
            <div className={`flex h-full items-center justify-center p-8 text-center font-sans text-xs ${viewMode === 'raw' ? 'text-zinc-400' : 'text-muted-foreground'}`}>
              {t.logs.noMatch}
            </div>
          ) : viewMode === 'friendly' ? (
            <div className="divide-y divide-border/60 py-1">
              {filtered.map(({ entry: e, friendly }) => (
                <div
                  key={e.seq}
                  className={`flex flex-col gap-1 px-3.5 py-2.5 transition-colors ${FRIENDLY_ROW_STYLES[friendly.tone]}`}
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-xs text-muted-foreground tabular-nums shrink-0 select-none">
                      {formatLogTime(e.time)}
                    </span>
                    <span
                      className={`inline-flex items-center rounded-md border px-2 py-0.5 text-[11px] font-medium shrink-0 ${FRIENDLY_BADGE_STYLES[friendly.tone]}`}
                    >
                      {friendly.badge}
                    </span>
                    {friendly.progress && (
                      <span className="inline-flex items-center rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground tabular-nums shrink-0">
                        {friendly.progress}
                      </span>
                    )}
                    <span
                      className={`text-[13px] leading-snug break-words ${
                        friendly.tone === 'error'
                          ? 'text-destructive font-medium'
                          : friendly.tone === 'warn'
                            ? 'text-amber-900 dark:text-amber-200 font-medium'
                            : friendly.tone === 'muted'
                              ? 'text-muted-foreground'
                              : 'text-foreground'
                      }`}
                    >
                      {friendly.title}
                    </span>
                  </div>
                  {friendly.detail && (
                    <p
                      className={`sm:pl-[4.5rem] text-xs leading-relaxed break-words ${
                        friendly.tone === 'error'
                          ? 'text-destructive/90'
                          : friendly.tone === 'warn'
                            ? 'text-amber-800/90 dark:text-amber-300/90'
                            : 'text-muted-foreground'
                      }`}
                    >
                      {friendly.detail}
                    </p>
                  )}
                </div>
              ))}
              <div ref={bottomRef} />
            </div>
          ) : (
            <div className="divide-y divide-zinc-900/80 py-1.5">
              {filtered.map(({ entry: e }) => {
                const isErr = e.level === 'ERROR'
                const isWarn = e.level === 'WARN'
                const rowTint = isErr
                  ? 'border-l-2 border-red-500 bg-red-500/10'
                  : isWarn
                    ? 'border-l-2 border-amber-500 bg-amber-500/10'
                    : 'border-l-2 border-transparent hover:bg-zinc-900/60'
                const badgeStyle = LEVEL_BADGE_STYLES[e.level] ?? LEVEL_BADGE_STYLES.INFO
                const attrEntries = Object.entries(e.attrs ?? {})

                return (
                  <div
                    key={e.seq}
                    className={`flex flex-wrap items-baseline gap-x-2.5 gap-y-1 px-3 py-1 transition-colors ${rowTint}`}
                  >
                    <span className="text-[11px] text-zinc-400 tabular-nums shrink-0 select-none">
                      {formatLogTime(e.time)}
                    </span>
                    <span
                      className={`inline-flex items-center rounded border px-1.5 py-0 text-[10px] font-semibold uppercase tracking-wide shrink-0 ${badgeStyle}`}
                    >
                      {e.level}
                    </span>
                    <span className={`break-words ${isErr ? 'text-red-200 font-medium' : isWarn ? 'text-amber-100' : 'text-zinc-100'}`}>
                      {e.msg}
                    </span>
                    {attrEntries.length > 0 && (
                      <span className="inline-flex flex-wrap items-center gap-1.5">
                        {attrEntries.map(([k, v]) => (
                          <span
                            key={k}
                            className="inline-flex items-center rounded bg-zinc-900 border border-zinc-800 px-1.5 py-0 text-[11px] text-zinc-300 break-all"
                          >
                            <span className="text-zinc-400">{k}=</span>
                            <span>{String(v)}</span>
                          </span>
                        ))}
                      </span>
                    )}
                  </div>
                )
              })}
              <div ref={bottomRef} />
            </div>
          )}
        </div>

        {/* Floating scroll-to-bottom button */}
        {!autoScroll && filtered.length > 0 && (
          <Button
            size="sm"
            variant="secondary"
            className="absolute bottom-3 right-4 gap-1.5 shadow-md"
            onClick={scrollToBottom}
          >
            <ArrowDown className="h-3.5 w-3.5" aria-hidden="true" />
            {t.logs.scrollBottom}
          </Button>
        )}
      </div>
    </div>
  )
}
