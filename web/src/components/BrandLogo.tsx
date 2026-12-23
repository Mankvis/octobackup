import { useId } from 'react'
import { cn } from '@/lib/utils'

interface BrandLogoProps {
  className?: string
  label?: string
}

/**
 * OctoBackup brand mark (OctoCat Shield).
 * Uses React useId() for linearGradient IDs so multiple instances on the same
 * page (e.g. TopBar + mobile navigation Sheet) never collide.
 */
export function BrandLogo({ className, label }: BrandLogoProps) {
  const uid = useId().replace(/:/g, '')
  const bgId = `octobackup-bg-${uid}`
  const shieldId = `octobackup-shield-${uid}`

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 64 64"
      fill="none"
      role={label ? 'img' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cn('shrink-0', className)}
    >
      <defs>
        <linearGradient id={bgId} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="#0f172a" />
          <stop offset="100%" stopColor="#1e293b" />
        </linearGradient>
        <linearGradient id={shieldId} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="#34d399" />
          <stop offset="100%" stopColor="#38bdf8" />
        </linearGradient>
      </defs>
      <rect x="2" y="2" width="60" height="60" rx="14" fill={`url(#${bgId})`} />
      <rect
        x="2.75"
        y="2.75"
        width="58.5"
        height="58.5"
        rx="13.25"
        fill="none"
        stroke="rgba(255,255,255,0.1)"
        strokeWidth="1.5"
      />
      <path
        d="M32 9.5 L50 16.5 V31 C50 42.2 42.3 50.2 32 54.5 C21.7 50.2 14 42.2 14 31 V16.5 Z"
        fill="rgba(16,185,129,0.12)"
        stroke={`url(#${shieldId})`}
        strokeWidth="2.4"
        strokeLinejoin="round"
      />
      <path
        d="M27.8 22 L24.6 17.5 Q23.6 16.4 23.2 18.1 L22.7 24.4 C22.1 25.8 21.9 27.3 21.9 28.8 C21.9 32.5 25.1 34.4 32 34.4 C38.9 34.4 42.1 32.5 42.1 28.8 C42.1 27.3 41.9 25.8 41.3 24.4 L40.8 18.1 Q40.4 16.4 39.4 17.5 L36.2 22 C34.9 21.6 33.5 21.4 32 21.4 C30.5 21.4 29.1 21.6 27.8 22 Z"
        fill="#f8fafc"
      />
      <ellipse cx="28.3" cy="28.2" rx="1.6" ry="2.1" fill="#0f172a" />
      <ellipse cx="35.7" cy="28.2" rx="1.6" ry="2.1" fill="#0f172a" />
      <path d="M25.5 33.2 C24.3 36.2 23 38 21.3 39" stroke="#f8fafc" strokeWidth="2.6" strokeLinecap="round" />
      <path d="M29.3 34 C29.1 37.6 28.4 40.5 27.1 42.8" stroke="#f8fafc" strokeWidth="2.6" strokeLinecap="round" />
      <path d="M34.7 34 C34.9 37.6 35.6 40.5 36.9 42.8" stroke="#f8fafc" strokeWidth="2.6" strokeLinecap="round" />
      <path d="M38.5 33.2 C39.7 36.2 41 38 42.7 39" stroke="#f8fafc" strokeWidth="2.6" strokeLinecap="round" />
    </svg>
  )
}
