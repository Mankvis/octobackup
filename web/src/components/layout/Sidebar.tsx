import { NavLink } from 'react-router'
import {
  Activity, FolderGit2, FolderSync, HardDrive, KeyRound, LayoutDashboard, LogOut,
} from 'lucide-react'
import { cn } from '@/lib/utils'
import { useI18n } from '@/lib/i18n'
import { useMeta } from '@/App'
import { logout } from '@/lib/api'
import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'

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
        'justify-start gap-3 text-muted-foreground hover:bg-destructive/10 hover:text-destructive transition-colors',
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

export default function Sidebar() {
  return (
    <aside className="hidden md:flex w-56 shrink-0 flex-col border-r bg-card/95 p-4">
      <div className="flex-1">
        <SidebarLinks />
      </div>
      <div className="mt-auto pt-4">
        <Separator className="mb-3" />
        <SignOutButton className="w-full" />
      </div>
    </aside>
  )
}
