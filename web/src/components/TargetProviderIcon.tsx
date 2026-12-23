import { cn } from '@/lib/utils'
import { PlatformIcon } from '@/components/PlatformIcon'

interface TargetProviderIconProps {
  provider: string
  className?: string
  size?: 'sm' | 'md'
  decorative?: boolean
}

/**
 * Recognizable vector brand/protocol icons for all Storage Target providers.
 * Reuses PlatformIcon for GitHub / Gitea / Forgejo and adds crisp marks for
 * GitLab, Google Drive, OneDrive, Dropbox, Aliyun Drive, S3/R2, WebDAV, and rclone.
 */
export function TargetProviderIcon({
  provider,
  className,
  size = 'md',
  decorative = true,
}: TargetProviderIconProps) {
  if (provider === 'github' || provider === 'gitea' || provider === 'forgejo') {
    return <PlatformIcon type={provider} className={className} size={size} decorative={decorative} />
  }

  const boxSize = size === 'sm' ? 'h-7 w-7 rounded-md' : 'h-8 w-8 rounded-lg'
  const svgSize = size === 'sm' ? 'h-4 w-4' : 'h-[18px] w-[18px]'
  const a11yProps = (label: string) =>
    decorative
      ? { 'aria-hidden': true as const }
      : { role: 'img' as const, 'aria-label': label }

  switch (provider) {
    case 'gitlab':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-[#FC6D26]/15 text-[#E24329] dark:bg-[#FC6D26]/20 dark:text-[#FC6D26] ring-1 ring-[#FC6D26]/25',
            boxSize,
            className,
          )}
          {...a11yProps('GitLab')}
        >
          <svg viewBox="0 0 24 24" fill="currentColor" className={svgSize} aria-hidden="true">
            <path d="M22.65 14.39 12 22.13 1.35 14.39a.84.84 0 0 1-.3-.94l1.22-3.78 2.44-7.51A.42.42 0 0 1 4.82 2a.43.43 0 0 1 .58 0 .42.42 0 0 1 .11.18l2.44 7.49h8.1l2.44-7.51A.42.42 0 0 1 18.6 2a.43.43 0 0 1 .58 0 .42.42 0 0 1 .11.18l2.44 7.51L23 13.45a.84.84 0 0 1-.35.94z" />
          </svg>
        </span>
      )

    case 'gdrive':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-emerald-500/12 text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-400 ring-1 ring-emerald-500/25',
            boxSize,
            className,
          )}
          {...a11yProps('Google Drive')}
        >
          <svg viewBox="0 0 24 24" fill="none" className={svgSize} aria-hidden="true">
            <path d="M8.6 3.5h6.8l6.1 10.6-3.4 5.9H5.9L2.5 14.1 8.6 3.5Z" stroke="currentColor" strokeWidth="1.9" strokeLinejoin="round" />
            <path d="M8.6 3.5 15.1 14.8M15.4 3.5 8.9 14.8M2.5 14.1h19" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
          </svg>
        </span>
      )

    case 'onedrive':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-[#0078D4]/15 text-[#0078D4] dark:bg-[#0078D4]/25 dark:text-[#4BA8FF] ring-1 ring-[#0078D4]/25',
            boxSize,
            className,
          )}
          {...a11yProps('OneDrive')}
        >
          <svg viewBox="0 0 24 24" fill="currentColor" className={svgSize} aria-hidden="true">
            <path d="M10.2 6.8a5.6 5.6 0 0 1 5.3 3.7 3.9 3.9 0 0 1 1.1-.15A4.1 4.1 0 0 1 20.7 14.5a4 4 0 0 1-4 4H7.1a4.3 4.3 0 0 1-1-8.48A5.6 5.6 0 0 1 10.2 6.8Z" />
          </svg>
        </span>
      )

    case 'dropbox':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-[#0061FF]/15 text-[#0061FF] dark:bg-[#0061FF]/25 dark:text-[#5B9BFF] ring-1 ring-[#0061FF]/25',
            boxSize,
            className,
          )}
          {...a11yProps('Dropbox')}
        >
          <svg viewBox="0 0 24 24" fill="currentColor" className={svgSize} aria-hidden="true">
            <path d="m7.5 3 4.5 3-4.5 3L3 6l4.5-3Zm9 0L21 6l-4.5 3L12 6l4.5-3ZM3 12l4.5-3L12 12l-4.5 3L3 12Zm13.5-3L21 12l-4.5 3L12 12l4.5-3ZM7.5 16.2 12 13.2l4.5 3L12 19.2l-4.5-3Z" />
          </svg>
        </span>
      )

    case 'aliyundrive':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-indigo-500/15 text-indigo-600 dark:bg-indigo-500/25 dark:text-indigo-400 ring-1 ring-indigo-500/25',
            boxSize,
            className,
          )}
          {...a11yProps('Aliyun Drive')}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" className={svgSize} aria-hidden="true">
            <path d="M6.5 17.5h11a4 4 0 0 0 .8-7.92A5.5 5.5 0 0 0 7.6 8.3 4.2 4.2 0 0 0 6.5 17.5Z" />
            <path d="M9.5 13.5 12 11l2.5 2.5" />
          </svg>
        </span>
      )

    case 's3':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-amber-500/15 text-amber-600 dark:bg-amber-500/25 dark:text-amber-400 ring-1 ring-amber-500/25',
            boxSize,
            className,
          )}
          {...a11yProps('S3 / Cloudflare R2')}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className={svgSize} aria-hidden="true">
            <ellipse cx="12" cy="6" rx="7" ry="3" />
            <path d="M5 6v10c0 1.66 3.13 3 7 3s7-1.34 7-3V6" />
            <path d="M5 11c0 1.66 3.13 3 7 3s7-1.34 7-3" />
          </svg>
        </span>
      )

    case 'webdav':
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-teal-500/15 text-teal-600 dark:bg-teal-500/25 dark:text-teal-400 ring-1 ring-teal-500/25',
            boxSize,
            className,
          )}
          {...a11yProps('WebDAV')}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className={svgSize} aria-hidden="true">
            <path d="M3 7a2 2 0 0 1 2-2h4.2l1.8 2H19a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7Z" />
            <path d="M9 13h6" />
            <path d="M12 10v6" />
          </svg>
        </span>
      )

    default: // rclone
      return (
        <span
          className={cn(
            'inline-flex shrink-0 items-center justify-center bg-sky-500/15 text-sky-600 dark:bg-sky-500/25 dark:text-sky-400 ring-1 ring-sky-500/25',
            boxSize,
            className,
          )}
          {...a11yProps('rclone')}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className={svgSize} aria-hidden="true">
            <path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z" />
            <path d="m9 15 2-2-2-2" />
            <path d="M13 15h2" />
          </svg>
        </span>
      )
  }
}
