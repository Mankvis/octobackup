import { useContext, useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import {
  AlertCircle, ArrowRight, Cloud, Eye, EyeOff, HardDrive,
  KeyRound, Loader2, Lock, Moon, ShieldCheck, Sun,
} from 'lucide-react'
import { login, resetRedirectingFlag, RateLimitApiError, ApiError } from '@/lib/api'
import { ThemeContext, useMeta } from '@/App'
import { useI18n, interpolate } from '@/lib/i18n'
import { BrandLogo } from '@/components/BrandLogo'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'

export default function Login() {
  const { meta, loading, refresh } = useMeta()
  const { theme, toggle: toggleTheme } = useContext(ThemeContext)
  const { t, locale, setLocale } = useI18n()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const rawNext = searchParams.get('next') ?? '/'
  const nextPath =
    rawNext.startsWith('/') && !rawNext.startsWith('//') && !rawNext.startsWith('/login')
      ? rawNext
      : '/'

  const [token, setToken] = useState('')
  const [showToken, setShowToken] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [rateLimitSecs, setRateLimitSecs] = useState(0)

  // Clear redirect flag when login page mounts
  useEffect(() => { resetRedirectingFlag() }, [])

  // If already authenticated redirect to next
  useEffect(() => {
    if (!loading && meta?.authenticated) {
      void navigate(nextPath, { replace: true })
    }
  }, [loading, meta, navigate, nextPath])

  // Rate-limit countdown
  useEffect(() => {
    if (rateLimitSecs <= 0) return
    const id = window.setInterval(() => {
      setRateLimitSecs(s => (s <= 1 ? 0 : s - 1))
    }, 1000)
    return () => window.clearInterval(id)
  }, [rateLimitSecs])

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!token.trim() || submitting || rateLimitSecs > 0) return
    setSubmitting(true)
    setError(null)
    try {
      await login(token.trim())
      setToken('')
      setShowToken(false)
      await refresh()
      void navigate(nextPath, { replace: true })
    } catch (err) {
      if (err instanceof RateLimitApiError) {
        setRateLimitSecs(err.retryAfter)
        setError(t.login.rateLimited.replace('{{ n }}', String(err.retryAfter)))
      } else if (err instanceof ApiError && err.status === 401) {
        setError(t.login.error)
      } else {
        setError(err instanceof Error ? err.message : t.login.error)
      }
    } finally {
      setSubmitting(false)
    }
  }

  const pillars = [
    {
      icon: ShieldCheck,
      title: t.login.pillarSafeTitle,
      desc: t.login.pillarSafeDesc,
      accent: 'text-emerald-400 bg-emerald-400/10 border-emerald-400/20',
    },
    {
      icon: Lock,
      title: t.login.pillarZeroTitle,
      desc: t.login.pillarZeroDesc,
      accent: 'text-sky-400 bg-sky-400/10 border-sky-400/20',
    },
    {
      icon: Cloud,
      title: t.login.pillarCloudTitle,
      desc: t.login.pillarCloudDesc,
      accent: 'text-teal-300 bg-teal-400/10 border-teal-400/20',
    },
  ]

  const isNoTokenMode = !loading && meta && !meta.auth_required

  return (
    <div className="relative min-h-screen grid lg:grid-cols-12 bg-background text-foreground">
      {/* Top-right floating utility controls (theme + language) */}
      <div className="fixed right-4 top-4 z-30 flex items-center gap-1.5 rounded-full border bg-card/85 px-1.5 py-1 shadow-xs backdrop-blur">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-7 rounded-full px-2.5 text-xs font-medium text-muted-foreground hover:text-foreground"
          aria-label={t.topbar.language}
          onClick={() => setLocale(locale === 'zh' ? 'en' : 'zh')}
        >
          {locale === 'zh' ? 'EN' : '中'}
        </Button>
        <div className="h-3.5 w-px bg-border" aria-hidden="true" />
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="h-7 w-7 rounded-full text-muted-foreground hover:text-foreground"
          title={t.topbar.themeToggle}
          aria-label={t.topbar.themeToggle}
          onClick={toggleTheme}
        >
          {theme === 'dark' ? <Sun className="h-3.5 w-3.5" aria-hidden="true" /> : <Moon className="h-3.5 w-3.5" aria-hidden="true" />}
        </Button>
      </div>

      {/* Left Brand Showcase Panel (desktop) */}
      <aside
        aria-label={t.login.brandAriaLabel}
        className="relative hidden lg:flex lg:col-span-6 xl:col-span-7 flex-col justify-between overflow-hidden bg-slate-950 text-slate-100 p-10 xl:p-14"
      >
        {/* Subtle atmospheric backdrop matching the OctoCat Shield palette */}
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 bg-auth-grid opacity-70"
        />
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -left-24 -top-24 h-96 w-96 rounded-full bg-emerald-500/15 blur-3xl"
        />
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -bottom-28 right-0 h-96 w-96 rounded-full bg-sky-500/15 blur-3xl"
        />

        {/* Brand Header */}
        <div className="relative z-10 flex items-center gap-3">
          <BrandLogo className="h-11 w-11 rounded-xl shadow-lg shadow-emerald-950/40" />
          <div className="flex items-center gap-2.5">
            <span className="text-lg font-bold tracking-tight text-white">octobackup</span>
            {meta?.version && (
              <span className="rounded-full border border-white/15 bg-white/5 px-2 py-0.5 font-mono text-[11px] text-slate-300">
                v{meta.version}
              </span>
            )}
          </div>
        </div>

        {/* Hero Copy & Pillars */}
        <div className="relative z-10 my-auto max-w-xl py-10 space-y-8">
          <div className="space-y-3">
            <h1 className="text-3xl xl:text-4xl font-bold tracking-tight text-white leading-tight">
              {t.login.heroTitle}
            </h1>
            <p className="text-sm xl:text-base text-slate-300/90 leading-relaxed">
              {t.login.heroDesc}
            </p>
          </div>

          <div className="space-y-3">
            {pillars.map(item => {
              const Icon = item.icon
              return (
                <div
                  key={item.title}
                  className="flex items-start gap-3.5 rounded-xl border border-white/10 bg-white/[0.035] p-4 backdrop-blur-xs"
                >
                  <div className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border ${item.accent}`}>
                    <Icon className="h-4 w-4" aria-hidden="true" />
                  </div>
                  <div className="min-w-0 space-y-0.5">
                    <p className="text-sm font-semibold text-white">{item.title}</p>
                    <p className="text-xs text-slate-300/85 leading-relaxed">{item.desc}</p>
                  </div>
                </div>
              )
            })}
          </div>
        </div>

        {/* Compact Protection Topology Footer */}
        <div className="relative z-10 flex flex-wrap items-center gap-2 text-xs text-slate-300/90">
          <span className="inline-flex items-center gap-1.5 rounded-md border border-white/10 bg-white/5 px-2.5 py-1 font-medium">
            {t.login.topologySource}
          </span>
          <ArrowRight className="h-3.5 w-3.5 text-emerald-400/80 shrink-0" aria-hidden="true" />
          <span className="inline-flex items-center gap-1.5 rounded-md border border-emerald-400/25 bg-emerald-400/10 px-2.5 py-1 font-medium text-emerald-200">
            <HardDrive className="h-3.5 w-3.5" aria-hidden="true" />
            {t.login.topologyLocal}
          </span>
          <ArrowRight className="h-3.5 w-3.5 text-sky-400/80 shrink-0" aria-hidden="true" />
          <span className="inline-flex items-center gap-1.5 rounded-md border border-sky-400/25 bg-sky-400/10 px-2.5 py-1 font-medium text-sky-200">
            <Cloud className="h-3.5 w-3.5" aria-hidden="true" />
            {t.login.topologyOffsite}
          </span>
        </div>
      </aside>

      {/* Right Auth Panel */}
      <main className="relative flex lg:col-span-6 xl:col-span-5 flex-col items-center justify-center px-6 pt-16 pb-12 lg:py-12 sm:px-10">
        <div className="w-full max-w-[400px] space-y-7">
          {/* Mobile / Tablet Brand Header */}
          <div className="flex flex-col items-center text-center lg:hidden space-y-3">
            <BrandLogo className="h-14 w-14 rounded-2xl shadow-md" label="octobackup" />
            <div className="flex items-center gap-2">
              <span className="text-xl font-bold tracking-tight">octobackup</span>
              {meta?.version && (
                <Badge variant="secondary" className="text-[11px] font-mono">
                  v{meta.version}
                </Badge>
              )}
            </div>
            <p className="text-xs text-muted-foreground max-w-xs">{t.login.heroDesc}</p>
          </div>

          {/* Auth Card */}
          <div className="rounded-2xl border bg-card p-6 sm:p-8 shadow-sm space-y-6">
            {loading ? (
              <div className="space-y-4 py-2">
                <Skeleton className="h-7 w-40 rounded-md" />
                <Skeleton className="h-4 w-64 rounded-md" />
                <Skeleton className="h-10 w-full rounded-md mt-4" />
                <Skeleton className="h-10 w-full rounded-md" />
              </div>
            ) : isNoTokenMode ? (
              <div className="space-y-5">
                <div className="space-y-1.5">
                  <Badge variant="outline" className="mb-1 text-xs">
                    {t.topbar.noAuth}
                  </Badge>
                  <h2 className="text-xl font-bold tracking-tight">octobackup</h2>
                  <p className="text-sm text-muted-foreground leading-relaxed">
                    {t.login.noTokenMode}
                  </p>
                </div>
                <Button
                  className="w-full h-10 gap-2"
                  onClick={() => void navigate('/', { replace: true })}
                >
                  <span>{t.login.enterDashboard}</span>
                  <ArrowRight className="h-4 w-4" aria-hidden="true" />
                </Button>
              </div>
            ) : (
              <>
                <div className="space-y-1.5">
                  <h2 className="text-xl font-bold tracking-tight">{t.login.title}</h2>
                  <p className="text-sm text-muted-foreground leading-relaxed">{t.login.desc}</p>
                </div>

                <form onSubmit={e => void handleSubmit(e)} className="space-y-4">
                  <div className="space-y-2">
                    <Label htmlFor="token" className="text-xs font-medium">
                      {t.login.tokenLabel}
                    </Label>
                    <div className="relative">
                      <KeyRound
                        className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground"
                        aria-hidden="true"
                      />
                      <Input
                        id="token"
                        type={showToken ? 'text' : 'password'}
                        placeholder={t.login.placeholder}
                        value={token}
                        onChange={e => setToken(e.target.value)}
                        className="h-10 pl-9 pr-10 font-mono text-sm"
                        autoComplete="current-password"
                        autoFocus
                        spellCheck={false}
                        disabled={submitting || rateLimitSecs > 0}
                      />
                      <button
                        type="button"
                        onClick={() => setShowToken(s => !s)}
                        aria-label={showToken ? t.login.hideToken : t.login.showToken}
                        title={showToken ? t.login.hideToken : t.login.showToken}
                        disabled={submitting}
                        className="absolute right-1.5 top-1/2 -translate-y-1/2 inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-40 transition-colors cursor-pointer"
                      >
                        {showToken
                          ? <EyeOff className="h-4 w-4" aria-hidden="true" />
                          : <Eye className="h-4 w-4" aria-hidden="true" />}
                      </button>
                    </div>
                  </div>

                  {error && (
                    <Alert variant="destructive" role="alert" className="py-2.5">
                      <AlertCircle className="h-4 w-4" aria-hidden="true" />
                      <AlertDescription className="text-xs leading-relaxed">
                        {rateLimitSecs > 0
                          ? t.login.rateLimited.replace('{{ n }}', String(rateLimitSecs))
                          : error}
                      </AlertDescription>
                    </Alert>
                  )}

                  <Button
                    type="submit"
                    className="w-full h-10 gap-2 font-medium"
                    disabled={!token.trim() || submitting || rateLimitSecs > 0}
                  >
                    {submitting ? (
                      <>
                        <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
                        <span>{t.login.submitting}</span>
                      </>
                    ) : rateLimitSecs > 0 ? (
                      <span className="tabular-nums">{interpolate(t.login.retryIn, { n: rateLimitSecs })}</span>
                    ) : (
                      <>
                        <span>{t.login.submit}</span>
                        <ArrowRight className="h-4 w-4" aria-hidden="true" />
                      </>
                    )}
                  </Button>

                  <details className="pt-1 text-xs">
                    <summary className="cursor-pointer select-none font-medium text-muted-foreground hover:text-foreground transition-colors">
                      {t.login.helpSummary}
                    </summary>
                    <p className="mt-2 rounded-lg border bg-muted/40 p-2.5 text-muted-foreground leading-relaxed">
                      {t.login.helpBody}
                    </p>
                  </details>
                </form>
              </>
            )}
          </div>

          {/* Security Footnote */}
          <p className="flex items-center justify-center gap-1.5 text-center text-[11px] text-muted-foreground">
            <Lock className="h-3 w-3 shrink-0" aria-hidden="true" />
            <span>{t.login.sessionNote}</span>
          </p>
        </div>
      </main>
    </div>
  )
}
