import type { HTMLAttributes } from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const alertVariants = cva('w-full rounded-lg border px-4 py-3 text-sm', {
  variants: {
    variant: {
      default: 'bg-background text-foreground',
      destructive: 'border-destructive/50 bg-destructive/10 text-destructive',
      warning: 'border-warning/60 bg-warning/15 text-warning-foreground',
      success: 'border-success/60 bg-success/10 text-success-foreground',
    },
  },
  defaultVariants: { variant: 'default' },
})

export interface AlertProps
  extends HTMLAttributes<HTMLDivElement>,
    VariantProps<typeof alertVariants> {
  role?: string
}

export function Alert({ className, variant, role = 'alert', ...props }: AlertProps) {
  return (
    <div role={role} className={cn(alertVariants({ variant }), className)} {...props} />
  )
}
