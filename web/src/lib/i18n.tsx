import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { zh } from '../locales/zh'
import { en } from '../locales/en'
import type { Translations } from '../locales/zh'

export type Locale = 'zh' | 'en'

const translations: Record<Locale, Translations> = { zh, en }

interface I18nContextValue {
  locale: Locale
  t: Translations
  setLocale: (l: Locale) => void
}

const I18nContext = createContext<I18nContextValue | null>(null)

function getInitialLocale(): Locale {
  try {
    const stored = localStorage.getItem('octobackup-locale')
    if (stored === 'zh' || stored === 'en') return stored
    const browser = navigator.language.toLowerCase()
    if (browser.startsWith('zh')) return 'zh'
  } catch { /* ignore */ }
  return 'en'
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(getInitialLocale)

  useEffect(() => {
    document.documentElement.lang = locale === 'zh' ? 'zh-CN' : 'en'
  }, [locale])

  function setLocale(l: Locale) {
    try { localStorage.setItem('octobackup-locale', l) } catch { /* ignore */ }
    setLocaleState(l)
  }

  return (
    <I18nContext.Provider value={{ locale, t: translations[locale], setLocale }}>
      {children}
    </I18nContext.Provider>
  )
}

export function useI18n() {
  const ctx = useContext(I18nContext)
  if (!ctx) throw new Error('useI18n must be used within I18nProvider')
  return ctx
}

/** Simple template interpolation: {{ key }} → value */
export function interpolate(template: string, vars: Record<string, string | number>): string {
  return template.replace(/{{\s*(\w+)\s*}}/g, (_, key: string) => String(vars[key] ?? ''))
}
