import * as React from 'react'
import { cn } from '@/lib/utils'

export interface SwitchProps extends Omit<React.InputHTMLAttributes<HTMLInputElement>, 'type'> {
  checked: boolean
}

const Switch = React.forwardRef<HTMLInputElement, SwitchProps>(
  ({ className, checked, ...props }, ref) => (
    <span className="relative inline-flex cursor-pointer items-center">
      <input
        type="checkbox"
        ref={ref}
        checked={checked}
        className="peer sr-only"
        {...props}
      />
      <span
        className={cn(
          'h-5 w-9 rounded-full transition-colors peer-focus-visible:ring-2 peer-focus-visible:ring-ring peer-focus-visible:ring-offset-2 peer-focus-visible:outline-none',
          checked ? 'bg-primary' : 'bg-input',
          className,
        )}
      />
      <span
        className={cn(
          'pointer-events-none absolute left-0.5 h-4 w-4 rounded-full bg-background shadow transition-transform',
          checked ? 'translate-x-4' : 'translate-x-0',
        )}
      />
    </span>
  ),
)
Switch.displayName = 'Switch'

export { Switch }
