import { cn } from '@/lib/utils'
import { useI18n } from '@/lib/i18n'

type StatusKey =
  | 'success'
  | 'partial_success'
  | 'failed'
  | 'running'
  | 'skipped'
  | 'empty'
  | 'archived'
  | 'cancelled'
  | 'interrupted'
  | 'updated'
  | 'pending'

const statusClasses: Record<StatusKey, string> = {
  success:         'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-400',
  updated:         'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-400',
  partial_success: 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-400',
  failed:          'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400',
  running:         'bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-400 animate-pulse',
  skipped:         'bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400',
  empty:           'bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400',
  archived:        'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400',
  cancelled:       'bg-orange-100 text-orange-700 dark:bg-orange-900/30 dark:text-orange-400',
  interrupted:     'bg-orange-100 text-orange-700 dark:bg-orange-900/30 dark:text-orange-400',
  pending:         'bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400',
}

const statusDot: Record<StatusKey, string> = {
  success:         'bg-emerald-500',
  updated:         'bg-emerald-500',
  partial_success: 'bg-amber-500',
  failed:          'bg-red-500',
  running:         'bg-blue-500',
  skipped:         'bg-zinc-400',
  empty:           'bg-zinc-400',
  archived:        'bg-slate-400',
  cancelled:       'bg-orange-500',
  interrupted:     'bg-orange-500',
  pending:         'bg-zinc-400',
}

interface StatusBadgeProps {
  status: string
  className?: string
  showDot?: boolean
}

export default function StatusBadge({ status, className, showDot = true }: StatusBadgeProps) {
  const { t } = useI18n()
  const key = status as StatusKey
  const label = t.status[key] ?? status
  const hint = key === 'skipped' ? t.repos.skippedHint : undefined

  return (
    <span
      title={hint}
      className={cn(
        'inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium',
        statusClasses[key] ?? 'bg-zinc-100 text-zinc-600 dark:bg-zinc-800 dark:text-zinc-400',
        className,
      )}
    >
      {showDot && (
        <span className={cn('h-1.5 w-1.5 rounded-full', statusDot[key] ?? 'bg-zinc-400')} />
      )}
      {label}
    </span>
  )
}
