import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { BrowserRouter, Routes, Route, Navigate, useLocation } from 'react-router'
import { I18nProvider } from '@/lib/i18n'
import { TooltipProvider } from '@/components/ui/tooltip'
import { getMeta, type MetaResponse } from '@/lib/api'
import Shell from '@/components/layout/Shell'
import Login from '@/pages/Login'
import Overview from '@/pages/Overview'
import Repositories from '@/pages/Repositories'
import Activity from '@/pages/Activity'
import Backups from '@/pages/Backups'
import BackupWizard from '@/pages/BackupWizard'
import Accounts from '@/pages/Accounts'
import Targets from '@/pages/Targets'

// ---- Theme ----
function getInitialTheme(): 'light' | 'dark' {
  try {
    const stored = localStorage.getItem('octobackup-theme')
    if (stored === 'light' || stored === 'dark') return stored
    if (window.matchMedia('(prefers-color-scheme: dark)').matches) return 'dark'
  } catch { /* ignore */ }
  return 'light'
}

export const ThemeContext = createContext<{
  theme: 'light' | 'dark'
  toggle: () => void
}>({ theme: 'light', toggle: () => {} })

function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setTheme] = useState<'light' | 'dark'>(getInitialTheme)
  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark')
  }, [theme])
  function toggle() {
    setTheme(prev => {
      const next = prev === 'light' ? 'dark' : 'light'
      try { localStorage.setItem('octobackup-theme', next) } catch { /* ignore */ }
      return next
    })
  }
  return <ThemeContext.Provider value={{ theme, toggle }}>{children}</ThemeContext.Provider>
}

// ---- Meta / Auth context ----
interface MetaState {
  loading: boolean
  meta: MetaResponse | null
  error: string | null
  refresh: () => Promise<void>
}

export const MetaContext = createContext<MetaState>({
  loading: true,
  meta: null,
  error: null,
  refresh: async () => {},
})

function MetaProvider({ children }: { children: ReactNode }) {
  const [loading, setLoading] = useState(true)
  const [meta, setMeta] = useState<MetaResponse | null>(null)
  const [error, setError] = useState<string | null>(null)

  async function fetchMeta() {
    setLoading(true)
    setError(null)
    try {
      const m = await getMeta()
      setMeta(m)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void fetchMeta() }, [])

  return (
    <MetaContext.Provider value={{ loading, meta, error, refresh: fetchMeta }}>
      {children}
    </MetaContext.Provider>
  )
}

export function useMeta() {
  return useContext(MetaContext)
}

// ---- Protected route ----
function RequireAuth({ children }: { children: ReactNode }) {
  const { meta, loading } = useMeta()
  const location = useLocation()

  if (loading) return null

  if (meta?.auth_required && !meta?.authenticated) {
    const next = location.pathname + location.search
    const target = next === '/' ? '/login' : `/login?next=${encodeURIComponent(next)}`
    return <Navigate to={target} replace />
  }

  return <>{children}</>
}

// ---- Router ----
function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<Login />} />
      <Route
        path="/"
        element={
          <RequireAuth>
            <Shell />
          </RequireAuth>
        }
      >
        <Route index element={<Overview />} />
        <Route path="repos" element={<Repositories />} />
        <Route path="backups" element={<Backups />} />
        <Route path="backups/new" element={<BackupWizard />} />
        <Route path="backups/:id/edit" element={<BackupWizard />} />
        <Route path="accounts" element={<Accounts />} />
        <Route path="targets" element={<Targets />} />
        <Route path="activity" element={<Activity />} />
        {/* Backward-compatible route redirects */}
        <Route path="runs" element={<Navigate to="/activity?tab=runs" replace />} />
        <Route path="logs" element={<Navigate to="/activity?tab=logs" replace />} />
        <Route path="settings" element={<Navigate to="/backups" replace />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  )
}

export default function App() {
  return (
    <ThemeProvider>
      <I18nProvider>
        <MetaProvider>
          <TooltipProvider>
            <BrowserRouter>
              <AppRoutes />
            </BrowserRouter>
          </TooltipProvider>
        </MetaProvider>
      </I18nProvider>
    </ThemeProvider>
  )
}
