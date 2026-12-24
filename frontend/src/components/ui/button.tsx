import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

/**
 * Pill controls on a white workspace. Solid ink is the one primary action;
 * quiet and outline controls stay light until hovered, and colour is reserved
 * for state.
 */
const button = cva(
  'inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-full font-medium ' +
    'transition-[background-color,border-color,color,box-shadow] disabled:pointer-events-none disabled:opacity-40',
  {
    variants: {
      variant: {
        solid: 'bg-ink text-white shadow-[0_1px_2px_rgba(0,0,0,0.14)] hover:bg-ink/85',
        outline: 'border border-rule bg-surface text-ink hover:bg-paper',
        quiet: 'text-ink-soft hover:bg-sunken hover:text-ink',
        danger: 'border border-failed/30 bg-surface text-failed hover:bg-failed/10',
      },
      size: {
        md: 'h-9 px-4 text-[13px]',
        sm: 'h-7 px-3 text-xs',
        icon: 'h-8 w-8',
        iconSm: 'h-6 w-6',
      },
    },
    defaultVariants: { variant: 'outline', size: 'md' },
  },
)

interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof button> {}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, ...props }, ref) => (
    <button ref={ref} className={cn(button({ variant, size }), className)} {...props} />
  ),
)
Button.displayName = 'Button'