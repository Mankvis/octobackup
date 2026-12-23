import { cn } from '@/lib/utils'

interface PlatformIconProps {
  type: string
  className?: string
  size?: 'sm' | 'md'
  decorative?: boolean
}

/**
 * Recognizable brand vector icons for GitHub, Gitea, and Forgejo.
 * Uses crisp 24x24 brand marks inside platform-tinted rounded badges.
 */
export function PlatformIcon({ type, className, size = 'md', decorative = true }: PlatformIconProps) {
  const boxSize = size === 'sm' ? 'h-7 w-7 rounded-md' : 'h-8 w-8 rounded-lg'
  const svgSize = size === 'sm' ? 'h-4 w-4' : 'h-[18px] w-[18px]'
  const a11yProps = (label: string) =>
    decorative
      ? { 'aria-hidden': true as const }
      : { role: 'img' as const, 'aria-label': label }

  switch (type) {
    case 'github':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-950 shadow-xs ring-1 ring-black/10 dark:ring-white/15',
            boxSize,
            className,
          )}
          {...a11yProps('GitHub')}
        >
          {/* Official GitHub Octocat mark */}
          <svg viewBox="0 0 24 24" fill="currentColor" className={svgSize} aria-hidden="true">
            <path
              fillRule="evenodd"
              clipRule="evenodd"
              d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0112 6.844c.85.004 1.705.115 2.504.337 1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.019 10.019 0 0022 12.017C22 6.484 17.522 2 12 2z"
            />
          </svg>
        </span>
      )

    case 'gitea':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-[#609926]/15 text-[#528520] dark:bg-[#609926]/25 dark:text-[#8fd149] ring-1 ring-[#609926]/25',
            boxSize,
            className,
          )}
          {...a11yProps('Gitea')}
        >
          {/* Gitea teacup & branch emblem */}
          <svg viewBox="0 0 24 24" fill="currentColor" className={svgSize} aria-hidden="true">
            <path d="M4.2 7.5C2.5 7.5 1.5 8.8 1.5 10.4c0 2.5 1.9 4.5 4.3 4.8.7 2.3 2.7 3.8 5.2 3.8h3.2c3.2 0 5.8-2.6 5.8-5.8V8.4a.9.9 0 0 0-.9-.9H4.2zm0 2h1.2v3.6c-1.1-.3-1.9-1.2-1.9-2.4 0-.7.3-1.2.7-1.2zm8.8.8a1 1 0 0 1 1 1v1.4l1.1 1.1a1 1 0 1 1-1.4 1.4l-1.4-1.4a1 1 0 0 1-.3-.7v-1.8a1 1 0 0 1 1-1z" />
          </svg>
        </span>
      )

    case 'forgejo':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-[#F97316]/15 text-[#EA580C] dark:bg-[#F97316]/25 dark:text-[#FB923C] ring-1 ring-[#F97316]/25',
            boxSize,
            className,
          )}
          {...a11yProps('Forgejo')}
        >
          {/* Forgejo dual-branch forge mark */}
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" className={svgSize} aria-hidden="true">
            <circle cx="7" cy="18" r="2.2" />
            <circle cx="17" cy="6" r="2.2" />
            <circle cx="17" cy="12" r="2.2" />
            <path d="M7 15.8V8.5A3.5 3.5 0 0 1 10.5 5H14.8" />
            <path d="M7 15.8v-.3A3.5 3.5 0 0 1 10.5 12h4.3" />
          </svg>
        </span>
      )

    default:
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-secondary text-secondary-foreground ring-1 ring-border',
            boxSize,
            className,
          )}
          {...a11yProps(type)}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className={svgSize} aria-hidden="true">
            <rect width="20" height="8" x="2" y="2" rx="2" ry="2" />
            <rect width="20" height="8" x="2" y="14" rx="2" ry="2" />
            <line x1="6" x2="6.01" y1="6" y2="6" />
            <line x1="6" x2="6.01" y1="18" y2="18" />
          </svg>
        </span>
      )
  }
}
