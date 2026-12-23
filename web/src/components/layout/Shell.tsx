import { useState, useEffect, useRef } from 'react'
import { Outlet } from 'react-router'
import TopBar from './TopBar'
import Sidebar from './Sidebar'
import { getStatus } from '@/lib/api'
import type { StatusResponse } from '@/lib/api'
import { useI18n } from '@/lib/i18n'

export default function Shell() {
  const { t } = useI18n()
  const [running, setRunning] = useState(false)
  const runningRef = useRef(false)
  const inFlightRef = useRef(false)

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>
    let cancelled = false

    async function poll() {
      if (inFlightRef.current) return
      if (document.hidden) {
        timer = setTimeout(poll, 5000)
        return
      }
      inFlightRef.current = true
      try {
        const status = await getStatus() as StatusResponse
        if (!cancelled) {
          const nextRunning = status.running ?? false
          runningRef.current = nextRunning
          setRunning(nextRunning)
        }
      } catch { /* ignore – TopBar degrades gracefully */ } finally {
        inFlightRef.current = false
      }
      if (!cancelled) {
        timer = setTimeout(poll, runningRef.current ? 2000 : 5000)
      }
    }

    void poll()

    function onVisibility() {
      if (!document.hidden && !cancelled) {
        clearTimeout(timer)
        void poll()
      }
    }
    document.addEventListener('visibilitychange', onVisibility)

    return () => {
      cancelled = true
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [])

  return (
    <div className="flex min-h-screen flex-col bg-background">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-3 focus:z-50 focus:rounded-md focus:bg-primary focus:px-3 focus:py-1.5 focus:text-xs focus:font-medium focus:text-primary-foreground focus:shadow-md"
      >
        {t.nav.skipToContent}
      </a>
      <TopBar running={running} />
      <div className="flex flex-1 min-h-0">
        <Sidebar />
        <main id="main-content" className="flex-1 overflow-auto p-4 md:p-7">
          <div className="mx-auto max-w-6xl">
            <Outlet />
          </div>
        </main>
      </div>
    </div>
  )
}
