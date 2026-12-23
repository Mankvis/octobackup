import { useContext, useState } from 'react'
import { Link } from 'react-router'
import { Menu, Sun, Moon } from 'lucide-react'
import { ThemeContext, useMeta } from '@/App'
import { useI18n } from '@/lib/i18n'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { SidebarLinks, SignOutButton } from './Sidebar'
import { BrandLogo } from '@/components/BrandLogo'
import { Separator } from '@/components/ui/separator'

interface TopBarProps {
  running?: boolean
}

export default function TopBar({ running = false }: TopBarProps) {
  const { theme, toggle } = useContext(ThemeContext)
  const { t, locale, setLocale } = useI18n()
  const { meta } = useMeta()
  const [mobileOpen, setMobileOpen] = useState(false)

  const authBadge = !meta?.auth_required
    ? <Badge variant="outline" className="hidden sm:flex">{t.topbar.noAuth}</Badge>
    : meta.authenticated
      ? <Badge variant="success" className="hidden sm:flex">{t.topbar.authenticated}</Badge>
      : <Badge variant="outline" className="hidden sm:flex">{t.topbar.unauthenticated}</Badge>

  return (
    <header className="sticky top-0 z-40 flex h-14 items-center gap-3 border-b bg-background/95 px-4 backdrop-blur">
      {/* Mobile menu */}
      <Button
        variant="ghost"
        size="icon"
        className="md:hidden"
        onClick={() => setMobileOpen(true)}
        aria-label={t.topbar.openNav}
      >
        <Menu className="h-5 w-5" />
      </Button>

      {/* Logo + version */}
      <Link
        to="/"
        className="flex items-center gap-2.5 font-semibold rounded-md px-1 -mx-1 py-0.5 hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-opacity"
      >
        <BrandLogo className="h-7 w-7 rounded-md shadow-xs" />
        <span className="text-sm font-bold tracking-tight">octobackup</span>
        {meta?.version && (
          <Badge variant="secondary" className="text-[11px] font-mono px-1.5 py-0 h-5">
            v{meta.version}
          </Badge>
        )}
      </Link>

      {/* Spacer */}
      <div className="flex-1" />

      {/* Running indicator pill */}
      <Link
        to="/activity?tab=logs"
        aria-label={running ? t.topbar.running : t.topbar.idle}
        className="inline-flex items-center gap-1.5 rounded-full border bg-muted/40 px-2.5 py-1 text-xs transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <span
          aria-hidden="true"
          className={
            running
              ? 'h-2 w-2 rounded-full bg-blue-500 animate-pulse'
              : 'h-2 w-2 rounded-full bg-emerald-500'
          }
        />
        <span className="hidden sm:inline text-muted-foreground font-medium">
          {running ? t.topbar.running : t.topbar.idle}
        </span>
      </Link>

      {authBadge}

      {/* Theme toggle */}
      <Button
        variant="ghost"
        size="icon"
        onClick={toggle}
        title={t.topbar.themeToggle}
        aria-label={t.topbar.themeToggle}
      >
        {theme === 'dark' ? <Sun className="h-4 w-4" aria-hidden="true" /> : <Moon className="h-4 w-4" aria-hidden="true" />}
      </Button>

      {/* Language toggle */}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="sm"
            className="text-xs font-medium px-2"
            aria-label={t.topbar.language}
          >
            {locale === 'zh' ? '中' : 'EN'}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem onClick={() => setLocale('zh')}>
            {t.topbar.zh}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => setLocale('en')}>
            {t.topbar.en}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      {/* Mobile nav sheet */}
      <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
        <SheetContent side="left" className="w-64 p-4">
          <SheetHeader>
            <SheetTitle className="flex items-center gap-2">
              <BrandLogo className="h-6 w-6 rounded-md" />
              <span>octobackup</span>
            </SheetTitle>
          </SheetHeader>
          <div className="mt-4">
            <SidebarLinks onNavigate={() => setMobileOpen(false)} />
            <Separator className="my-4" />
            <SignOutButton className="w-full" />
          </div>
        </SheetContent>
      </Sheet>
    </header>
  )
}
