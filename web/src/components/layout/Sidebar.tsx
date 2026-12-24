import { NavLink } from 'react-router'
import {
  Activity, FolderGit2, FolderSync, HardDrive, KeyRound, LayoutDashboard, LogOut,
} from 'lucide-react'
import { cn } from '@/lib/utils'
import { useI18n } from '@/lib/i18n'
import { useMeta } from '@/App'
import { logout } from '@/lib/api'
import { Button } from '@/components/ui/button'

type NavLabelKey = 'overview' | 'backups' | 'repos' | 'activity' | 'accounts' | 'targets'

interface NavGroup {
  groupKey: 'groupWorkspace' | 'groupResources'
  items: {
    to: string
    labelKey: NavLabelKey
    icon: typeof LayoutDashboard
    exact?: boolean
  }[]
}

export const NAV_GROUPS: NavGroup[] = [
  {
    groupKey: 'groupWorkspace',
    items: [
      { to: '/', labelKey: 'overview', icon: LayoutDashboard, exact: true },
      { to: '/backups', labelKey: 'backups', icon: FolderSync },
      { to: '/repos', labelKey: 'repos', icon: FolderGit2 },
      { to: '/activity', labelKey: 'activity', icon: Activity },
    ],
  },
  {
    groupKey: 'groupResources',
    items: [
      { to: '/accounts', labelKey: 'accounts', icon: KeyRound },
      { to: '/targets', labelKey: 'targets', icon: HardDrive },
    ],
  },
]

export function SidebarLinks({ onNavigate }: { onNavigate?: () => void }) {
  const { t } = useI18n()
  const { meta } = useMeta()
  const disabled = Boolean(meta?.auth_required && !meta?.authenticated)

  return (
    <nav className="flex flex-col gap-5">
      {NAV_GROUPS.map(group => (
        <div key={group.groupKey} className="flex flex-col gap-1">
          <p className="px-3 pb-1 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground/70">
            {t.nav[group.groupKey]}
          </p>
          {group.items.map(item => {
            const Icon = item.icon
            const label = t.nav[item.labelKey]
            const locked = disabled && item.to !== '/'
            return locked ? (
              <button
                key={item.to}
                type="button"
                disabled
                aria-disabled="true"
                aria-label={`${label} — ${t.repos.noAuthAlert}`}
                title={t.repos.noAuthAlert}
                className="flex items-center gap-3 rounded-md px-3 py-2 text-sm text-muted-foreground/50 cursor-not-allowed text-left"
              >
                <Icon className="h-4 w-4" />
                {label}
              </button>
            ) : (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.exact}
                onClick={onNavigate}
                className={({ isActive }) =>
                  cn(
                    'relative flex items-center gap-3 rounded-md px-3 py-2 text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                    isActive
                      ? 'bg-secondary text-foreground font-medium shadow-2xs before:absolute before:left-0 before:top-1.5 before:bottom-1.5 before:w-[3px] before:rounded-r-full before:bg-emerald-500'
                      : 'text-muted-foreground hover:bg-accent/70 hover:text-foreground',
                  )
                }
              >
                <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
                {label}
              </NavLink>
            )
          })}
        </div>
      ))}
    </nav>
  )
}

export function SignOutButton({ className }: { className?: string }) {
  const { t } = useI18n()
  const { meta } = useMeta()
  if (!meta?.authenticated) return null
  return (
    <Button
      variant="ghost"
      className={cn(
        'h-9 justify-start gap-3 px-3 text-sm font-normal text-muted-foreground hover:bg-destructive/10 hover:text-destructive transition-colors',
        className,
      )}
      onClick={async () => {
        try { await logout() } catch { /* ignore */ }
        window.location.replace('/login')
      }}
    >
      <LogOut className="h-4 w-4 shrink-0" aria-hidden="true" />
      {t.nav.signOut}
    </Button>
  )
}

export function SidebarFooter() {
  const { meta } = useMeta()
  const showSignOut = Boolean(meta?.authenticated)

  if (!showSignOut && !meta?.version) return null

  return (
    <div className="mt-auto pt-3 border-t border-border/60 space-y-1.5">
      {showSignOut && <SignOutButton className="w-full" />}
      {meta?.version && (
        <div
          className={cn(
            'flex items-center justify-between px-3 text-[11px] text-muted-foreground/75',
            showSignOut ? 'pt-1.5 border-t border-border/40' : 'py-1',
          )}
        >
          <span className="inline-flex items-center gap-2 font-mono tabular-nums tracking-tight">
            <span className="h-1.5 w-1.5 rounded-full bg-emerald-500/80 shrink-0" aria-hidden="true" />
            <span>v{meta.version}</span>
          </span>
          <a
            href="https://github.com/Mankvis/octobackup"
            target="_blank"
            rel="noopener noreferrer"
            title="GitHub · OctoBackup"
            aria-label="GitHub"
            className="inline-flex h-6 w-6 items-center justify-center rounded-md text-muted-foreground/70 hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors"
          >
            <svg viewBox="0 0 24 24" fill="currentColor" className="h-3.5 w-3.5" aria-hidden="true">
              <path d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2Z" />
            </svg>
          </a>
        </div>
      )}
    </div>
  )
}

export default function Sidebar() {
  return (
    <aside className="hidden md:flex w-56 shrink-0 flex-col border-r bg-card/95 p-3.5">
      <div className="flex-1">
        <SidebarLinks />
      </div>
      <SidebarFooter />
    </aside>
  )
}
