import { Badge } from '@/components/ui/badge'
import { useI18n } from '@/lib/i18n'

interface TokenBadgeProps {
  configured: boolean
  source: string
}

export function TokenBadge({ configured, source }: TokenBadgeProps) {
  const { t } = useI18n()
  const labels: Record<string, string> = {
    env: t.common.tokenSources.env,
    file: t.common.tokenSources.file,
    managed: t.common.tokenSources.managed,
    none: t.common.tokenSources.none,
  }
  const label = labels[source] ?? source
  if (!configured) return <Badge variant="outline">{t.common.tokenSources.none}</Badge>
  if (source === 'env') return <Badge variant="info">{label}</Badge>
  if (source === 'file') return <Badge variant="warning">{label}</Badge>
  if (source === 'managed') return <Badge variant="success">{label}</Badge>
  return <Badge variant="secondary">{label}</Badge>
}
