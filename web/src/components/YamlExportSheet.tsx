import { useState } from 'react'
import { Copy, Download } from 'lucide-react'
import { exportConfig, type ConfigUpdatePayload } from '@/lib/api'
import { useI18n } from '@/lib/i18n'
import { Button } from '@/components/ui/button'
import {
  Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle,
} from '@/components/ui/sheet'
import { Alert, AlertDescription } from '@/components/ui/alert'

interface YamlExportButtonProps {
  getPayload: () => Omit<ConfigUpdatePayload, 'secrets'>
  label?: string
  variant?: 'outline' | 'ghost' | 'default' | 'secondary'
  size?: 'sm' | 'default'
  className?: string
}

export function YamlExportButton({
  getPayload, label, variant = 'outline', size = 'default', className,
}: YamlExportButtonProps) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [yaml, setYaml] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  async function handleOpen() {
    setBusy(true); setErr(null)
    try {
      const res = await exportConfig(getPayload() as ConfigUpdatePayload)
      setYaml(res.yaml)
      setOpen(true)
    } catch (e) {
      setErr(e instanceof Error ? e.message : t.common.error)
    } finally { setBusy(false) }
  }

  function handleCopy() {
    if (!yaml) return
    void navigator.clipboard.writeText(yaml).then(() => {
      setCopied(true); setTimeout(() => setCopied(false), 2000)
    })
  }

  function handleDownload() {
    if (!yaml) return
    const blob = new Blob([yaml], { type: 'text/yaml' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url; a.download = 'config.yaml'; a.click()
    URL.revokeObjectURL(url)
  }

  return (
    <>
      {err && (
        <Alert variant="destructive" className="mt-2 py-2">
          <AlertDescription className="text-xs">{err}</AlertDescription>
        </Alert>
      )}
      <Button variant={variant} size={size} disabled={busy} onClick={() => void handleOpen()} className={className}>
        {busy ? t.common.loading : (label ?? t.common.exportYaml)}
      </Button>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent side="right" className="w-full sm:max-w-2xl overflow-y-auto">
          <SheetHeader>
            <SheetTitle>{t.common.yamlSheetTitle}</SheetTitle>
            <SheetDescription className="flex gap-2 pt-1">
              <Button size="sm" variant="outline" className="gap-1.5" onClick={handleCopy}>
                <Copy className="h-3.5 w-3.5" />
                {copied ? t.common.copied : t.common.copy}
              </Button>
              <Button size="sm" variant="outline" className="gap-1.5" onClick={handleDownload}>
                <Download className="h-3.5 w-3.5" />
                {t.common.download}
              </Button>
            </SheetDescription>
          </SheetHeader>
          <pre className="mt-4 rounded-md bg-muted p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-words">
            {yaml}
          </pre>
        </SheetContent>
      </Sheet>
    </>
  )
}
