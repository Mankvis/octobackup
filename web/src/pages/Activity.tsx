import { useSearchParams } from 'react-router'
import { History, Terminal } from 'lucide-react'
import { useI18n } from '@/lib/i18n'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import Runs from '@/pages/Runs'
import Logs from '@/pages/Logs'

export default function Activity() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') === 'logs' ? 'logs' : 'runs'

  function handleTabChange(next: string) {
    setParams({ tab: next }, { replace: true })
  }

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-2xl font-bold tracking-tight">{t.activity.title}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t.activity.subtitle}</p>
      </div>

      <Tabs value={tab} onValueChange={handleTabChange}>
        <TabsList>
          <TabsTrigger value="runs">
            <History className="h-4 w-4" />
            {t.activity.tabRuns}
          </TabsTrigger>
          <TabsTrigger value="logs">
            <Terminal className="h-4 w-4" />
            {t.activity.tabLogs}
          </TabsTrigger>
        </TabsList>

        <TabsContent value="runs" className="mt-4">
          <Runs embedded />
        </TabsContent>
        <TabsContent value="logs" className="mt-4">
          <Logs embedded />
        </TabsContent>
      </Tabs>
    </div>
  )
}
