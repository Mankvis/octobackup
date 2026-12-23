import * as React from 'react'
import { cn } from '@/lib/utils'

// Lightweight shadcn-style Tabs built on plain React state
// (no extra Radix dependency required).

interface TabsContextValue {
  value: string
  setValue: (v: string) => void
}

const TabsContext = React.createContext<TabsContextValue | null>(null)

function useTabsCtx(component: string): TabsContextValue {
  const ctx = React.useContext(TabsContext)
  if (!ctx) throw new Error(`<${component}> must be used within <Tabs>`)
  return ctx
}

interface TabsProps extends Omit<React.HTMLAttributes<HTMLDivElement>, 'onChange'> {
  value?: string
  defaultValue?: string
  onValueChange?: (v: string) => void
}

export function Tabs({ value, defaultValue, onValueChange, className, children, ...props }: TabsProps) {
  const [internal, setInternal] = React.useState(defaultValue ?? '')
  const current = value !== undefined ? value : internal
  const ctx = React.useMemo<TabsContextValue>(
    () => ({
      value: current,
      setValue: (v: string) => {
        if (value === undefined) setInternal(v)
        onValueChange?.(v)
      },
    }),
    [current, onValueChange, value],
  )
  return (
    <TabsContext.Provider value={ctx}>
      <div className={className} {...props}>{children}</div>
    </TabsContext.Provider>
  )
}

export function TabsList({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      role="tablist"
      className={cn(
        'inline-flex h-9 items-center justify-center rounded-lg bg-muted p-1 text-muted-foreground',
        className,
      )}
      {...props}
    />
  )
}

interface TabsTriggerProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  value: string
}

export function TabsTrigger({ value, className, onClick, ...props }: TabsTriggerProps) {
  const { value: current, setValue } = useTabsCtx('TabsTrigger')
  const active = current === value
  return (
    <button
      type="button"
      role="tab"
      aria-selected={active}
      data-state={active ? 'active' : 'inactive'}
      className={cn(
        'inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-md px-3 py-1 text-sm font-medium transition-all',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50',
        active
          ? 'bg-background text-foreground shadow'
          : 'text-muted-foreground hover:text-foreground',
        className,
      )}
      onClick={(e) => { onClick?.(e); setValue(value) }}
      {...props}
    />
  )
}

interface TabsContentProps extends React.HTMLAttributes<HTMLDivElement> {
  value: string
}

export function TabsContent({ value, className, children, ...props }: TabsContentProps) {
  const { value: current } = useTabsCtx('TabsContent')
  if (current !== value) return null
  return (
    <div
      role="tabpanel"
      data-state={current === value ? 'active' : 'inactive'}
      className={cn('mt-2 focus-visible:outline-none', className)}
      {...props}
    >
      {children}
    </div>
  )
}
