import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import {
  AlertCircle, ArrowLeft, ArrowRight, BookMarked, Check, CheckCircle2,
  Cloud, Database, FileCode2, FolderGit2, HardDrive, Info, KeyRound,
  Package, RefreshCw, Star,
} from 'lucide-react'
import {
  getStatus, probeSource,
  type AccountConfig, type BackupConfig, type ProbeRepo, type ScheduleConfig,
  type SourceConfig, type SourceSummary, type StatusResponse,
} from '@/lib/api'
import { useI18n, interpolate } from '@/lib/i18n'
import {
  useConfigState, isValidId, mkSourceDraft, payloadFromParts, platformLabel,
  splitList, uniqueId, formatCronHuman,
} from '@/lib/configUtils'
import { providerLabel, summarizeTargetLocation } from '@/lib/targetProviders'
import { PlatformIcon } from '@/components/PlatformIcon'
import { TargetProviderIcon } from '@/components/TargetProviderIcon'
import { YamlExportButton } from '@/components/YamlExportSheet'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Checkbox } from '@/components/ui/checkbox'
import { Switch } from '@/components/ui/switch'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

type StepNum = 1 | 2 | 3 | 4

export default function BackupWizard() {
  const { id: editId } = useParams<{ id?: string }>()
  const [searchParams] = useSearchParams()
  const preselectedAccountId = searchParams.get('account') ?? ''
  const isEdit = Boolean(editId)
  const navigate = useNavigate()
  const { t, locale } = useI18n()
  const {
    noAuth, loading, error, writable, parts, saving, reload, commit,
  } = useConfigState()

  const routeKey = editId ?? `__new__:${preselectedAccountId}`
  const [step, setStep] = useState<StepNum>(1)
  const [maxStep, setMaxStep] = useState<StepNum>(1)
  const [initKey, setInitKey] = useState<string | null>(null)

  // Account enrichment (keyed by account ID or source ID)
  const [statusMap, setStatusMap] = useState<Record<string, SourceSummary>>({})

  // Account selection (create only — accounts are managed on /accounts)
  const [selectedExistingId, setSelectedExistingId] = useState<string>('')

  // Draft objects
  const [draft, setDraft] = useState<SourceConfig>(() => mkSourceDraft('my-backup'))
  const [orgsRaw, setOrgsRaw] = useState('')
  const [excludeOrgsRaw, setExcludeOrgsRaw] = useState('')
  const [excludeRaw, setExcludeRaw] = useState('')
  const [pickMode, setPickMode] = useState(false)

  useEffect(() => {
    if (noAuth) return
    let cancelled = false
    async function load() {
      try {
        const s = await getStatus() as StatusResponse
        if (!cancelled) {
          const next: Record<string, SourceSummary> = {}
          if ('sources' in s && Array.isArray(s.sources)) {
            for (const item of s.sources) next[item.id] = item
          }
          if ('accounts' in s && Array.isArray(s.accounts)) {
            for (const item of s.accounts) next[item.id] = item
          }
          setStatusMap(next)
        }
      } catch { /* non-fatal enrichment */ }
    }
    void load()
    return () => { cancelled = true }
  }, [noAuth])

  const [schedDraft, setSchedDraft] = useState<ScheduleConfig>({
    enabled: true, cron: '0 3 * * *', run_on_startup: false,
  })
  const [backupDraft, setBackupDraft] = useState<BackupConfig | null>(null)

  // Probe state
  const [probing, setProbing] = useState(false)
  const [probedRepos, setProbedRepos] = useState<ProbeRepo[]>([])
  const [probeErr, setProbeErr] = useState<string | null>(null)
  const [repoSearch, setRepoSearch] = useState('')
  const autoProbedRef = useRef(false)

  // Validation / Save feedback
  const [stepErr, setStepErr] = useState<string | null>(null)
  const [saveErr, setSaveErr] = useState<string | null>(null)

  // Initialize (and re-initialize when switching between /backups/new and /backups/:id/edit)
  useEffect(() => {
    if (!parts || initKey === routeKey) return
    setStep(1)
    setMaxStep(isEdit ? 4 : 1)
    setStepErr(null)
    setSaveErr(null)
    setProbedRepos([])
    setProbeErr(null)
    setRepoSearch('')
    autoProbedRef.current = false
    setSchedDraft({ ...parts.schedule })
    setBackupDraft({ ...parts.backup })

    if (isEdit && editId) {
      const existing = parts.sources.find(s => s.id === editId)
      if (existing) {
        setDraft({
          ...existing,
          orgs: [...existing.orgs],
          exclude_orgs: [...existing.exclude_orgs],
          include: [...existing.include],
          exclude: [...existing.exclude],
          targets: [...existing.targets],
        })
        setOrgsRaw(existing.orgs.join(', '))
        setExcludeOrgsRaw(existing.exclude_orgs.join(', '))
        setExcludeRaw(existing.exclude.join('\n'))
        setPickMode(existing.include.length > 0)
      }
    } else {
      const existingTaskIds = parts.sources.map(s => s.id)
      if (parts.accounts.length > 0) {
        const initial = parts.accounts.find(a => a.id === preselectedAccountId) ?? parts.accounts[0]
        setSelectedExistingId(initial.id)
        const base = mkSourceDraft(uniqueId(`${initial.id}-backup`, existingTaskIds))
        setDraft({
          ...base,
          account_id: initial.id,
          type: initial.type,
          base_url: initial.base_url,
          token_env: initial.token_env,
          token_configured: initial.token_configured,
          token_source: initial.token_source,
          affiliation: initial.type === 'github' ? 'owner' : '',
        })
        setOrgsRaw('')
        setExcludeOrgsRaw('')
        setExcludeRaw('')
        setPickMode(false)
      } else {
        setSelectedExistingId('')
        setDraft(mkSourceDraft(uniqueId('github-backup', existingTaskIds)))
        setOrgsRaw('')
        setExcludeOrgsRaw('')
        setExcludeRaw('')
        setPickMode(false)
      }
    }
    setInitKey(routeKey)
  }, [parts, initKey, routeKey, isEdit, editId, preselectedAccountId])

  const selectedExistingAccount = useMemo(
    () => parts?.accounts.find(a => a.id === selectedExistingId) ?? null,
    [parts?.accounts, selectedExistingId],
  )

  const linkedEditAccount = useMemo(() => {
    if (!parts || !isEdit) return null
    const aid = draft.account_id || draft.id
    return parts.accounts.find(a => a.id === aid) ?? null
  }, [parts, isEdit, draft.account_id, draft.id])

  // Auto-probe once in edit mode if token is already configured
  useEffect(() => {
    if (initKey !== routeKey || !isEdit || autoProbedRef.current) return
    if (!draft.token_configured && !linkedEditAccount?.token_configured) return
    autoProbedRef.current = true
    void runProbe(draft, orgsRaw, draft.account_id || editId)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initKey, routeKey, isEdit])

  function handleSelectExistingAccount(acc: AccountConfig) {
    if (!parts) return
    setSelectedExistingId(acc.id)
    setProbedRepos([])
    setProbeErr(null)
    setStepErr(null)
    const existingTaskIds = parts.sources.map(s => s.id)
    setDraft(prev => ({
      ...prev,
      id: uniqueId(`${acc.id}-backup`, existingTaskIds),
      account_id: acc.id,
      type: acc.type,
      base_url: acc.base_url,
      token_env: acc.token_env,
      token_configured: acc.token_configured,
      token_source: acc.token_source,
      affiliation: acc.type === 'github' ? (prev.affiliation || 'owner') : '',
      orgs: [],
      exclude_orgs: [],
      include: [],
    }))
    setOrgsRaw('')
    setExcludeOrgsRaw('')
    setPickMode(false)
  }

  async function runProbe(
    targetDraft: SourceConfig = draft,
    targetOrgs: string = orgsRaw,
    accountIdOverride?: string,
  ) {
    setProbing(true)
    setProbeErr(null)
    try {
      const cleanOrgs = splitList(targetOrgs)
      const probeAccountId = accountIdOverride ?? (isEdit ? (targetDraft.account_id || editId) : (selectedExistingId || undefined))
      const res = await probeSource({
        account_id: probeAccountId,
        source_id: isEdit ? editId : undefined,
        type: targetDraft.type,
        base_url: targetDraft.type === 'github' ? undefined : (targetDraft.base_url.trim() || undefined),
        token_env: targetDraft.token_env.trim() || undefined,
        affiliation: targetDraft.type === 'github' ? (targetDraft.affiliation || 'owner') : undefined,
        orgs: cleanOrgs.length > 0 ? cleanOrgs : undefined,
        include_forks: targetDraft.include_forks,
        include_archived: targetDraft.include_archived,
      })
      setProbedRepos(res.repos)
    } catch (e) {
      setProbeErr(e instanceof Error ? e.message : t.accounts.testFailed)
    } finally {
      setProbing(false)
    }
  }

  function validateStep1(): boolean {
    if (!parts) return false
    setStepErr(null)
    if (!isEdit && parts.accounts.length === 0) {
      setStepErr(t.wizard.noAccountsDesc)
      return false
    }
    if (!isEdit && !selectedExistingAccount) {
      setStepErr(t.wizard.noAccountsDesc)
      return false
    }
    const id = draft.id.trim()
    if (!isValidId(id)) {
      setStepErr(t.wizard.step1ErrorId)
      return false
    }
    if (!isEdit && parts.sources.some(s => s.id === id)) {
      setStepErr(t.wizard.step1ErrorDup)
      return false
    }
    if (draft.type !== 'github' && !draft.base_url.trim()) {
      setStepErr(t.wizard.step1ErrorUrl)
      return false
    }
    return true
  }

  function handleNext() {
    if (step === 1 && !validateStep1()) return
    setStepErr(null)
    setStep(prev => {
      const next = prev < 4 ? ((prev + 1) as StepNum) : prev
      setMaxStep(m => (next > m ? next : m))
      return next
    })
  }

  function handlePrev() {
    setStepErr(null)
    setStep(prev => (prev > 1 ? ((prev - 1) as StepNum) : prev))
  }

  function toggleInclude(fullName: string) {
    setDraft(prev => ({
      ...prev,
      include: prev.include.includes(fullName)
        ? prev.include.filter(x => x !== fullName)
        : [...prev.include, fullName],
    }))
  }

  function toggleTarget(tid: string) {
    setDraft(prev => ({
      ...prev,
      targets: prev.targets.includes(tid)
        ? prev.targets.filter(x => x !== tid)
        : [...prev.targets, tid],
    }))
  }

  function buildNextParts() {
    if (!parts || !backupDraft) return null
    const id = draft.id.trim()
    const accountId = isEdit ? (draft.account_id || '') : (selectedExistingAccount?.id || draft.account_id || '')
    const finalSource: SourceConfig = {
      ...draft,
      id,
      account_id: accountId,
      orgs: splitList(orgsRaw),
      exclude_orgs: splitList(excludeOrgsRaw),
      include: pickMode ? draft.include : [],
      exclude: pickMode ? [] : excludeRaw.split('\n').map(x => x.trim()).filter(Boolean),
    }
    const nextSources = isEdit
      ? parts.sources.map(s => (s.id === editId ? finalSource : s))
      : [...parts.sources, finalSource]
    return {
      ...parts,
      sources: nextSources,
      backup: backupDraft,
      schedule: schedDraft,
    }
  }

  async function handleSave() {
    const nextParts = buildNextParts()
    if (!nextParts) return
    setSaveErr(null)
    const res = await commit(nextParts)
    if (!res.ok) {
      setSaveErr(res.conflict ? t.common.conflictError : (res.error ?? t.common.error))
      return
    }
    void navigate('/backups')
  }

  if (noAuth) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-bold">{isEdit ? t.wizard.editTitle : t.wizard.createTitle}</h1>
        <Alert variant="warning">
          <Info className="h-4 w-4" />
          <AlertDescription>{t.repos.noAuthAlert}</AlertDescription>
        </Alert>
      </div>
    )
  }

  if (loading || initKey !== routeKey || !parts || !backupDraft) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-10 w-64 rounded-lg" />
        <Skeleton className="h-14 w-full rounded-lg" />
        <Skeleton className="h-72 w-full rounded-lg" />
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
          <button className="underline" onClick={() => void reload()}>{t.common.retry}</button>
        </AlertDescription>
      </Alert>
    )
  }

  if (isEdit && editId && !parts.sources.some(s => s.id === editId)) {
    return (
      <div className="space-y-4">
        <Alert variant="destructive">
          <AlertCircle className="h-4 w-4" />
          <AlertDescription>{interpolate(t.wizard.notFound, { id: editId })}</AlertDescription>
        </Alert>
        <Button variant="outline" size="sm" asChild>
          <Link to="/backups">{t.wizard.backToList}</Link>
        </Button>
      </div>
    )
  }

  const filteredRepos = probedRepos.filter(r =>
    !repoSearch || r.full_name.toLowerCase().includes(repoSearch.toLowerCase()),
  )
  const steps: { num: StepNum; label: string }[] = [
    { num: 1, label: t.wizard.step1 },
    { num: 2, label: t.wizard.step2 },
    { num: 3, label: t.wizard.step3 },
    { num: 4, label: t.wizard.step4 },
  ]

  const reviewAssets: string[] = [t.backups.assetGit, t.backups.assetMeta]
  if (draft.include_wikis) reviewAssets.push(t.backups.assetWiki)
  if (draft.include_lfs) reviewAssets.push(t.backups.assetLfs)
  if (draft.type === 'github' && draft.include_gists) reviewAssets.push(t.backups.assetGists)
  if (draft.type === 'github' && draft.include_starred) reviewAssets.push(t.backups.assetStarred)

  return (
    <div className="pb-24 space-y-6">
      {/* Top breadcrumb & title */}
      <div className="space-y-2">
        <Link
          to="/backups"
          className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          {t.wizard.backToList}
        </Link>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h1 className="text-2xl font-bold tracking-tight">
            {isEdit
              ? `${t.wizard.editTitle}: ${draft.name || statusMap[draft.account_id || draft.id]?.email || statusMap[draft.account_id || draft.id]?.username || editId}`
              : t.wizard.createTitle}
          </h1>
          <YamlExportButton
            size="sm"
            getPayload={() => payloadFromParts(buildNextParts() ?? parts)}
          />
        </div>
      </div>

      {!writable && (
        <Alert>
          <Info className="h-4 w-4" />
          <AlertDescription>{t.common.readonlyBanner}</AlertDescription>
        </Alert>
      )}

      {/* Horizontal 4-Step Stepper */}
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {steps.map(item => {
          const active = step === item.num
          const done = step > item.num
          const canClick = isEdit || item.num <= maxStep || item.num === step + 1
          return (
            <button
              key={item.num}
              type="button"
              disabled={!canClick}
              onClick={() => {
                if (item.num === step) return
                if (step === 1 && item.num > 1 && !validateStep1()) return
                if (isEdit || item.num <= maxStep || item.num === step + 1) {
                  setStep(item.num)
                  setMaxStep(m => (item.num > m ? item.num : m))
                }
              }}
              className={cn(
                'flex items-center gap-2.5 rounded-lg border px-3 py-2.5 text-left transition-colors disabled:opacity-50 disabled:cursor-not-allowed',
                active
                  ? 'border-primary bg-primary/5 text-foreground'
                  : done
                    ? 'border-border bg-card text-foreground hover:bg-accent'
                    : 'border-border/60 bg-card/50 text-muted-foreground hover:bg-accent/50',
              )}
            >
              <span
                className={cn(
                  'flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold',
                  active
                    ? 'bg-primary text-primary-foreground'
                    : done
                      ? 'bg-emerald-600 text-white'
                      : 'bg-muted text-muted-foreground',
                )}
              >
                {done ? <Check className="h-3.5 w-3.5" /> : item.num}
              </span>
              <span className="text-xs sm:text-sm font-medium truncate">{item.label}</span>
            </button>
          )
        })}
      </div>

      {stepErr && (
        <Alert variant="destructive">
          <AlertCircle className="h-4 w-4" />
          <AlertDescription>{stepErr}</AlertDescription>
        </Alert>
      )}

      {/* ─────────────────────── STEP 1: Account & Repos ─────────────────────── */}
      {step === 1 && (
        <div className="space-y-6">
          {/* Account Card */}
          <Card>
            <CardHeader className="pb-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <CardTitle className="text-base">
                  {isEdit ? t.wizard.editAccountHeader : t.wizard.selectAccountLabel}
                </CardTitle>
                <Link to="/accounts" className="text-xs text-primary hover:underline font-medium">
                  {t.wizard.goToAccounts}
                </Link>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              {/* Empty accounts onboarding (create mode) */}
              {!isEdit && parts.accounts.length === 0 && (
                <div className="rounded-lg border border-dashed p-8 text-center space-y-2.5">
                  <KeyRound className="h-9 w-9 mx-auto text-muted-foreground/60" aria-hidden="true" />
                  <p className="font-medium text-sm">{t.wizard.noAccountsTitle}</p>
                  <p className="text-xs text-muted-foreground max-w-md mx-auto">{t.wizard.noAccountsDesc}</p>
                  <Button size="sm" asChild className="mt-1">
                    <Link to="/accounts">{t.wizard.goToAccountsBtn}</Link>
                  </Button>
                </div>
              )}

              {/* Existing account picker (create mode) */}
              {!isEdit && parts.accounts.length > 0 && (
                <div className="space-y-4">
                  <div className="grid gap-3 sm:grid-cols-2">
                    {parts.accounts.map(acc => {
                      const selected = acc.id === selectedExistingId
                      const st = statusMap[acc.id]
                      const label = st?.email || st?.username || acc.name || acc.id
                      return (
                        <button
                          key={acc.id}
                          type="button"
                          onClick={() => handleSelectExistingAccount(acc)}
                          className={cn(
                            'flex items-center gap-3 rounded-lg border p-3 text-left transition-all focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring cursor-pointer',
                            selected
                              ? 'border-primary bg-primary/5 ring-1 ring-primary'
                              : 'hover:bg-accent/50',
                          )}
                        >
                          <PlatformIcon type={acc.type} />
                          <div className="min-w-0 flex-1">
                            <p className="text-sm font-medium truncate">{label}</p>
                            <div className="flex items-center gap-1.5 mt-0.5 flex-wrap">
                              <Badge variant="secondary" className="text-[11px]">{platformLabel(acc.type)}</Badge>
                              {acc.type !== 'github' && acc.base_url && (
                                <span className="text-xs font-mono text-muted-foreground truncate">
                                  {acc.base_url.replace(/^https?:\/\//, '')}
                                </span>
                              )}
                            </div>
                          </div>
                        </button>
                      )
                    })}
                  </div>

                  {selectedExistingAccount && (
                    <div className="space-y-3 rounded-md border bg-muted/30 p-3.5">
                      <div className="space-y-1.5">
                        <Label htmlFor="wiz-new-id">{t.wizard.newTaskIdLabel}</Label>
                        <Input
                          id="wiz-new-id"
                          value={draft.id}
                          onChange={e => setDraft(prev => ({ ...prev, id: e.target.value }))}
                          className="font-mono max-w-md"
                        />
                        <p className="text-xs text-muted-foreground">{t.wizard.newTaskIdHint}</p>
                      </div>

                      <div className="flex items-center gap-2 text-xs text-emerald-700 dark:text-emerald-400">
                        <CheckCircle2 className="h-4 w-4 shrink-0" aria-hidden="true" />
                        <span>
                          {selectedExistingAccount.token_source === 'env' || selectedExistingAccount.token_source === 'file'
                            ? interpolate(t.wizard.envReuseHint, {
                              env: selectedExistingAccount.token_env || (selectedExistingAccount.type === 'github' ? 'GITHUB_TOKEN' : 'GITEA_TOKEN'),
                            })
                            : t.wizard.managedReuseHint}
                        </span>
                      </div>
                    </div>
                  )}
                </div>
              )}

              {/* Edit mode account summary */}
              {isEdit && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-muted/30 p-3">
                  <div className="flex items-center gap-3 min-w-0">
                    <PlatformIcon type={linkedEditAccount?.type || draft.type} />
                    <div className="min-w-0">
                      <p className="text-sm font-medium truncate">
                        {statusMap[draft.account_id || draft.id]?.email
                          || statusMap[draft.account_id || draft.id]?.username
                          || linkedEditAccount?.name
                          || draft.account_id
                          || draft.id}
                      </p>
                      <div className="flex items-center gap-1.5 mt-0.5">
                        <Badge variant="secondary" className="text-[11px]">
                          {platformLabel(linkedEditAccount?.type || draft.type)}
                        </Badge>
                        {(linkedEditAccount?.type || draft.type) !== 'github' && (linkedEditAccount?.base_url || draft.base_url) && (
                          <span className="text-xs font-mono text-muted-foreground truncate">
                            {(linkedEditAccount?.base_url || draft.base_url).replace(/^https?:\/\//, '')}
                          </span>
                        )}
                      </div>
                    </div>
                  </div>
                </div>
              )}
            </CardContent>
          </Card>

          {/* Repository Selection Card */}
          <Card>
            <CardHeader className="pb-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2 flex-wrap">
                  <CardTitle className="text-base">{t.wizard.repoSectionTitle}</CardTitle>
                  {probedRepos.length > 0 && (
                    <Badge variant="success" className="text-xs">
                      {interpolate(t.wizard.fetchedBadge, { total: probedRepos.length })}
                    </Badge>
                  )}
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="gap-1.5"
                  disabled={probing}
                  onClick={() => void runProbe()}
                >
                  <RefreshCw className={`h-3.5 w-3.5 ${probing ? 'animate-spin' : ''}`} />
                  {probing ? t.wizard.fetching : t.wizard.fetchRepos}
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              {probeErr && (
                <Alert variant="destructive" className="py-2">
                  <AlertCircle className="h-4 w-4" />
                  <AlertDescription className="text-xs">{probeErr}</AlertDescription>
                </Alert>
              )}

              {/* Mode radio cards */}
              <div className="grid gap-3 sm:grid-cols-2">
                <button
                  type="button"
                  onClick={() => {
                    setPickMode(false)
                    setDraft(prev => ({ ...prev, include: [] }))
                  }}
                  className={cn(
                    'flex items-start gap-3 rounded-lg border p-3.5 text-left transition-all',
                    !pickMode
                      ? 'border-primary bg-primary/5 ring-1 ring-primary'
                      : 'hover:bg-accent/50',
                  )}
                >
                  <input
                    type="radio"
                    readOnly
                    checked={!pickMode}
                    className="mt-0.5 h-4 w-4 accent-primary pointer-events-none"
                  />
                  <div>
                    <p className="text-sm font-medium">{t.wizard.modeAllTitle}</p>
                    <p className="text-xs text-muted-foreground mt-0.5">{t.wizard.modeAllDesc}</p>
                  </div>
                </button>

                <button
                  type="button"
                  onClick={() => {
                    setPickMode(true)
                    if (draft.include.length === 0 && probedRepos.length > 0) {
                      setDraft(prev => ({ ...prev, include: probedRepos.map(r => r.full_name) }))
                    }
                  }}
                  className={cn(
                    'flex items-start gap-3 rounded-lg border p-3.5 text-left transition-all',
                    pickMode
                      ? 'border-primary bg-primary/5 ring-1 ring-primary'
                      : 'hover:bg-accent/50',
                  )}
                >
                  <input
                    type="radio"
                    readOnly
                    checked={pickMode}
                    className="mt-0.5 h-4 w-4 accent-primary pointer-events-none"
                  />
                  <div>
                    <p className="text-sm font-medium">{t.wizard.modePickTitle}</p>
                    <p className="text-xs text-muted-foreground mt-0.5">{t.wizard.modePickDesc}</p>
                  </div>
                </button>
              </div>

              {/* Fork + Archived checkboxes */}
              <div className="flex flex-wrap gap-5">
                <label className="flex items-center gap-2 cursor-pointer text-sm">
                  <Checkbox
                    checked={draft.include_forks}
                    onChange={e => setDraft(prev => ({ ...prev, include_forks: (e.target as HTMLInputElement).checked }))}
                  />
                  {t.wizard.includeForks}
                </label>
                <label className="flex items-center gap-2 cursor-pointer text-sm">
                  <Checkbox
                    checked={draft.include_archived}
                    onChange={e => setDraft(prev => ({ ...prev, include_archived: (e.target as HTMLInputElement).checked }))}
                  />
                  {t.wizard.includeArchived}
                </label>
              </div>

              {/* All mode: exclude textarea */}
              {!pickMode && (
                <div className="space-y-1.5">
                  <Label htmlFor="wiz-excl">{t.wizard.excludePatterns}</Label>
                  <textarea
                    id="wiz-excl"
                    className="flex min-h-16 w-full rounded-md border border-input bg-background px-3 py-2 font-mono text-xs placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    value={excludeRaw}
                    onChange={e => setExcludeRaw(e.target.value)}
                    placeholder="owner/legacy-repo"
                  />
                </div>
              )}

              {/* Pick mode: live repo checklist */}
              {pickMode && (
                <div className="space-y-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={probedRepos.length === 0}
                      onClick={() => setDraft(prev => ({ ...prev, include: probedRepos.map(r => r.full_name) }))}
                    >
                      {t.wizard.selectAll}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => setDraft(prev => ({ ...prev, include: [] }))}
                    >
                      {t.wizard.deselectAll}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={probedRepos.length === 0}
                      onClick={() => setDraft(prev => ({
                        ...prev,
                        include: probedRepos.filter(r => r.private).map(r => r.full_name),
                      }))}
                    >
                      {t.wizard.onlyPrivate}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={probedRepos.length === 0}
                      onClick={() => setDraft(prev => ({
                        ...prev,
                        include: probedRepos.filter(r => !r.private).map(r => r.full_name),
                      }))}
                    >
                      {t.wizard.onlyPublic}
                    </Button>
                    <span className="ml-auto text-xs text-muted-foreground">
                      {interpolate(t.wizard.selectedCounter, {
                        selected: draft.include.length,
                        total: probedRepos.length,
                      })}
                    </span>
                  </div>

                  {draft.include.length === 0 && (
                    <Alert variant="warning" className="py-2">
                      <AlertDescription className="text-xs">{t.wizard.emptyPickWarning}</AlertDescription>
                    </Alert>
                  )}

                  {probedRepos.length > 0 ? (
                    <>
                      <Input
                        value={repoSearch}
                        onChange={e => setRepoSearch(e.target.value)}
                        placeholder={t.wizard.searchRepos}
                      />
                      <div className="max-h-80 overflow-y-auto rounded-md border divide-y">
                        {draft.include
                          .filter(n => !probedRepos.some(r => r.full_name === n))
                          .map(n => (
                            <label key={n} className="flex items-center gap-2.5 cursor-pointer px-3 py-2 hover:bg-accent/50 text-sm">
                              <Checkbox checked onChange={() => toggleInclude(n)} />
                              <span className="flex-1 font-mono text-xs truncate">{n}</span>
                              <Badge variant="secondary" className="text-[11px]">{t.wizard.savedBadge}</Badge>
                            </label>
                          ))}
                        {filteredRepos.map(r => (
                          <label key={r.full_name} className="flex items-center gap-2.5 cursor-pointer px-3 py-2 hover:bg-accent/50 text-sm">
                            <Checkbox
                              checked={draft.include.includes(r.full_name)}
                              onChange={() => toggleInclude(r.full_name)}
                            />
                            <span className="flex-1 font-mono text-xs truncate">{r.full_name}</span>
                            <div className="flex items-center gap-1 flex-wrap shrink-0">
                              {r.private
                                ? <Badge variant="secondary" className="text-[11px]">{t.wizard.badgePrivate}</Badge>
                                : <Badge variant="outline" className="text-[11px]">{t.wizard.badgePublic}</Badge>}
                              {r.fork && <Badge variant="outline" className="text-[11px]">{t.wizard.badgeFork}</Badge>}
                              {r.archived && <Badge variant="warning" className="text-[11px]">{t.wizard.badgeArchived}</Badge>}
                              {r.has_wiki && <Badge variant="info" className="text-[11px]">{t.wizard.badgeWiki}</Badge>}
                            </div>
                          </label>
                        ))}
                      </div>
                    </>
                  ) : (
                    <div className="rounded-md border border-dashed p-6 text-center space-y-2">
                      <p className="text-xs text-muted-foreground">{t.wizard.clickFetchHint}</p>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="gap-1.5"
                        disabled={probing}
                        onClick={() => void runProbe()}
                      >
                        <RefreshCw className={`h-3.5 w-3.5 ${probing ? 'animate-spin' : ''}`} />
                        {probing ? t.wizard.fetching : t.wizard.fetchRepos}
                      </Button>
                    </div>
                  )}
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      {/* ─────────────────────── STEP 2: Backup Content ─────────────────────── */}
      {step === 2 && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">{t.wizard.assetsTitle}</CardTitle>
            <CardDescription>{t.wizard.assetsDesc}</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="grid gap-3 sm:grid-cols-2">
              <AssetOptionCard
                icon={<FolderGit2 className="h-4 w-4" />}
                title={t.wizard.assetGitTitle}
                desc={t.wizard.assetGitDesc}
                checked
                locked
                badge={t.wizard.alwaysOn}
              />
              <AssetOptionCard
                icon={<Database className="h-4 w-4" />}
                title={t.wizard.assetMetaTitle}
                desc={t.wizard.assetMetaDesc}
                checked
                locked
                badge={t.wizard.alwaysOn}
              />
              <AssetOptionCard
                icon={<BookMarked className="h-4 w-4" />}
                title={t.wizard.assetWikiTitle}
                desc={t.wizard.assetWikiDesc}
                checked={draft.include_wikis}
                onChange={v => setDraft(prev => ({ ...prev, include_wikis: v }))}
              />
              <AssetOptionCard
                icon={<Package className="h-4 w-4" />}
                title={t.wizard.assetLfsTitle}
                desc={t.wizard.assetLfsDesc}
                checked={draft.include_lfs}
                onChange={v => setDraft(prev => ({ ...prev, include_lfs: v }))}
              />
              {draft.type === 'github' && (
                <>
                  <AssetOptionCard
                    icon={<FileCode2 className="h-4 w-4" />}
                    title={t.wizard.assetGistsTitle}
                    desc={t.wizard.assetGistsDesc}
                    checked={draft.include_gists}
                    onChange={v => setDraft(prev => ({ ...prev, include_gists: v }))}
                  />
                  <AssetOptionCard
                    icon={<Star className="h-4 w-4" />}
                    title={t.wizard.assetStarredTitle}
                    desc={t.wizard.assetStarredDesc}
                    checked={draft.include_starred}
                    onChange={v => setDraft(prev => ({ ...prev, include_starred: v }))}
                  />
                </>
              )}
              <AssetOptionCard
                icon={<Info className="h-4 w-4" />}
                title={t.wizard.assetIssuesTitle}
                desc={t.wizard.assetIssuesDesc}
                checked={false}
                planned
                badge={t.wizard.planned}
              />
            </div>
          </CardContent>
        </Card>
      )}

      {/* ─────────────────────── STEP 3: Destinations ─────────────────────── */}
      {step === 3 && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">{t.wizard.targetsTitle}</CardTitle>
            <CardDescription>{t.wizard.targetsDesc}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-5">
            {/* Local store (always on) */}
            <div className="flex items-start gap-3 rounded-lg border border-primary/40 bg-primary/5 p-4">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                <HardDrive className="h-4 w-4" />
              </div>
              <div className="flex-1 min-w-0">
                <div className="flex items-center gap-2 flex-wrap">
                  <p className="text-sm font-semibold">{t.wizard.localCardTitle}</p>
                  <Badge variant="success" className="text-[11px]">{t.wizard.alwaysOn}</Badge>
                </div>
                <p className="text-xs text-muted-foreground mt-0.5 font-mono truncate">
                  {interpolate(t.wizard.localCardDesc, { dir: backupDraft.data_dir })}
                </p>
              </div>
              <Checkbox checked disabled readOnly className="mt-1" />
            </div>

            {/* Off-site targets */}
            <div className="space-y-3">
              <div className="flex items-center justify-between">
                <Label>{t.wizard.offsiteTargetsLabel}</Label>
                <Link to="/targets" className="text-xs text-primary hover:underline">
                  {t.wizard.goToTargets}
                </Link>
              </div>

              {parts.targets.length === 0 ? (
                <div className="rounded-lg border border-dashed p-6 text-center space-y-2">
                  <Cloud className="h-8 w-8 mx-auto text-muted-foreground/60" />
                  <p className="text-sm font-medium">{t.wizard.noOffsiteTitle}</p>
                  <p className="text-xs text-muted-foreground max-w-md mx-auto">{t.wizard.noOffsiteDesc}</p>
                  <Button variant="outline" size="sm" asChild className="mt-1">
                    <Link to="/targets">{t.wizard.goToTargets}</Link>
                  </Button>
                </div>
              ) : (
                <div className="grid gap-3 sm:grid-cols-2">
                  {parts.targets.map(tg => {
                    const checked = draft.targets.includes(tg.id)
                    return (
                      <label
                        key={tg.id}
                        className={cn(
                          'flex items-start gap-3 rounded-lg border p-3.5 cursor-pointer transition-all',
                          checked
                            ? 'border-primary bg-primary/5 ring-1 ring-primary'
                            : 'hover:bg-accent/50',
                        )}
                      >
                        <Checkbox
                          checked={checked}
                          onChange={() => toggleTarget(tg.id)}
                          className="mt-1"
                        />
                        <TargetProviderIcon provider={tg.type} size="sm" className="mt-0.5" />
                        <div className="min-w-0 flex-1 space-y-1">
                          <div className="flex items-center gap-1.5 flex-wrap">
                            <span className="font-medium text-sm truncate">{tg.name || tg.id}</span>
                            <Badge variant="secondary" className="text-[11px]">{providerLabel(tg.type, locale)}</Badge>
                          </div>
                          <p className="font-mono text-xs text-muted-foreground truncate">
                            {summarizeTargetLocation(tg)}
                          </p>
                        </div>
                      </label>
                    )
                  })}
                </div>
              )}
            </div>
          </CardContent>
        </Card>
      )}

      {/* ─────────────────────── STEP 4: Schedule & Review ─────────────────────── */}
      {step === 4 && (
        <div className="space-y-6">
          {saveErr && (
            <Alert variant="destructive">
              <AlertCircle className="h-4 w-4" />
              <AlertDescription>{saveErr}</AlertDescription>
            </Alert>
          )}

          {/* Review Summary */}
          <Card className="bg-muted/20">
            <CardHeader className="pb-3">
              <CardTitle className="text-base">{t.wizard.reviewCardTitle}</CardTitle>
            </CardHeader>
            <CardContent className="grid gap-3 text-sm sm:grid-cols-2">
              <div>
                <p className="text-xs text-muted-foreground">{t.wizard.reviewTask}</p>
                <p className="font-mono font-medium mt-0.5">{draft.id}</p>
              </div>
              <div>
                <p className="text-xs text-muted-foreground">{t.wizard.reviewAccount}</p>
                <p className="font-medium mt-0.5">{platformLabel(draft.type)}</p>
              </div>
              <div>
                <p className="text-xs text-muted-foreground">{t.wizard.reviewRepos}</p>
                <p className="font-medium mt-0.5">
                  {pickMode && draft.include.length > 0
                    ? interpolate(t.backups.selectedRepos, { n: draft.include.length })
                    : t.backups.allRepos}
                </p>
              </div>
              <div>
                <p className="text-xs text-muted-foreground">{t.wizard.reviewAssets}</p>
                <div className="flex flex-wrap gap-1 mt-1">
                  {reviewAssets.map(a => (
                    <Badge key={a} variant="secondary" className="text-xs font-normal">{a}</Badge>
                  ))}
                </div>
              </div>
              <div className="sm:col-span-2">
                <p className="text-xs text-muted-foreground">{t.wizard.reviewTargets}</p>
                <div className="flex flex-wrap gap-1.5 mt-1">
                  <Badge variant="outline" className="text-xs">{t.backups.localOnly}</Badge>
                  {draft.targets.map(tid => {
                    const tg = parts.targets.find(x => x.id === tid)
                    return (
                      <span key={tid} className="inline-flex items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-0.5 text-xs font-medium">
                        <TargetProviderIcon provider={tg?.type ?? 'rclone'} size="sm" className="h-4 w-4 rounded-xs ring-0" />
                        <span>{tg?.name || tid}</span>
                      </span>
                    )
                  })}
                </div>
              </div>
            </CardContent>
          </Card>

          {/* Schedule & Safety */}
          <Card>
            <CardHeader className="pb-3">
              <CardTitle className="text-base">{t.wizard.scheduleTitle}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <Alert variant="info" className="py-2.5">
                <Info className="h-4 w-4" />
                <AlertDescription className="text-xs">{t.wizard.globalScheduleNote}</AlertDescription>
              </Alert>

              <div className="flex flex-wrap gap-6">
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
                <Label htmlFor="w-cron">{t.backups.cronLabel}</Label>
                <div className="flex items-center gap-3 flex-wrap">
                  <Input
                    id="w-cron"
                    value={schedDraft.cron}
                    onChange={e => setSchedDraft({ ...schedDraft, cron: e.target.value })}
                    className="font-mono max-w-xs"
                  />
                  <span className="text-xs text-muted-foreground">
                    {formatCronHuman(schedDraft.cron, locale)}
                  </span>
                </div>
              </div>

              {/* Safe preset */}
              <div className="rounded-md border bg-muted/30 p-3.5 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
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
                <div className="grid gap-3 sm:grid-cols-3">
                  <div className="space-y-1">
                    <Label htmlFor="w-conc" className="text-xs">{t.backups.maxConcurrency}</Label>
                    <Input
                      id="w-conc"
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
                  <div className="space-y-1">
                    <Label htmlFor="w-int" className="text-xs">{t.backups.requestInterval}</Label>
                    <Input
                      id="w-int"
                      value={backupDraft.request_interval}
                      onChange={e => setBackupDraft({ ...backupDraft, request_interval: e.target.value })}
                      className="font-mono"
                    />
                  </div>
                  <label className="flex items-center gap-2 cursor-pointer text-xs self-end pb-2.5">
                    <Switch
                      checked={backupDraft.skip_unchanged}
                      onChange={e => setBackupDraft({ ...backupDraft, skip_unchanged: (e.target as HTMLInputElement).checked })}
                    />
                    {t.backups.skipUnchanged}
                  </label>
                </div>
              </div>
            </CardContent>
          </Card>
        </div>
      )}

      {/* Sticky Bottom Stepper Footer */}
      <div className="fixed inset-x-0 bottom-0 z-40 border-t bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/80">
        <div className="mx-auto flex max-w-6xl items-center justify-between gap-3 px-4 py-3 md:pl-60">
          <Button
            type="button"
            variant="outline"
            disabled={step === 1}
            onClick={handlePrev}
            className="gap-1.5"
          >
            <ArrowLeft className="h-4 w-4" />
            {t.wizard.prev}
          </Button>

          <span className="text-xs text-muted-foreground hidden sm:inline">
            {step} / 4 · {steps[step - 1].label}
          </span>

          {step < 4 ? (
            <Button type="button" onClick={handleNext} className="gap-1.5">
              {t.wizard.next}
              <ArrowRight className="h-4 w-4" />
            </Button>
          ) : (
            <Button
              type="button"
              disabled={saving || !writable}
              onClick={() => void handleSave()}
              className="gap-1.5"
            >
              <Check className="h-4 w-4" />
              {saving ? t.common.saving : t.wizard.saveAndApply}
            </Button>
          )}
        </div>
      </div>
    </div>
  )
}

function AssetOptionCard({
  icon, title, desc, checked, onChange, locked, planned, badge,
}: {
  icon: React.ReactNode
  title: string
  desc: string
  checked: boolean
  onChange?: (next: boolean) => void
  locked?: boolean
  planned?: boolean
  badge?: string
}) {
  const disabled = Boolean(locked || planned)
  return (
    <label
      className={cn(
        'flex items-start gap-3 rounded-lg border p-3.5 transition-all',
        disabled
          ? 'opacity-70 bg-muted/20 cursor-default'
          : checked
            ? 'border-primary bg-primary/5 ring-1 ring-primary cursor-pointer'
            : 'hover:bg-accent/50 cursor-pointer',
      )}
    >
      <Checkbox
        checked={checked}
        disabled={disabled}
        onChange={e => onChange?.((e.target as HTMLInputElement).checked)}
        className="mt-0.5"
      />
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex items-center gap-2 flex-wrap">
          <span className="text-muted-foreground">{icon}</span>
          <span className="text-sm font-medium">{title}</span>
          {badge && (
            <Badge variant={planned ? 'secondary' : 'outline'} className="text-[11px] ml-auto">
              {badge}
            </Badge>
          )}
        </div>
        <p className="text-xs text-muted-foreground">{desc}</p>
      </div>
    </label>
  )
}
