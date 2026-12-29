import type { ButtonHTMLAttributes } from 'react'

import clsx from 'clsx'
import { Loader2 } from 'lucide-react'

export function SwitchButton({ on, ...props }: { on: boolean } & ButtonHTMLAttributes<HTMLButtonElement>) {
  return <button {...props} type="button" role="switch" aria-checked={on} />
}

// An on/off setting: its label, then a track whose knob sits right and lights accent while on, dimmed where it cannot change.
// `small`: the track alone, the label only its accessible name. `busy`: the knob spins in place, clicks do nothing.
export function Switch({
  label,
  on,
  onChange,
  disabled,
  busy,
  title,
  small,
}: {
  label: string
  on: boolean
  onChange: (on: boolean) => void
  disabled?: boolean
  busy?: boolean
  title?: string
  small?: boolean
}) {
  return (
    <SwitchButton
      on={on}
      aria-label={small ? label : undefined}
      aria-busy={busy || undefined}
      disabled={disabled}
      title={title}
      onClick={() => !busy && onChange(!on)}
      className={clsx(
        'inline-flex items-center outline-none focus-visible:ring-2 focus-visible:ring-accent/60',
        small ? '-my-0.5 h-6 flex-none rounded-full phone:my-0' : 'h-8 gap-2 rounded-lg px-2 text-12',
        disabled ? 'cursor-default opacity-40' : 'cursor-pointer text-mute hover:bg-hover/60 hover:text-fg',
        small && !disabled && 'hover:bg-transparent',
      )}
    >
      {!small && label}
      <span
        aria-hidden
        className={clsx(
          'relative h-4 w-7 flex-none rounded-full transition-colors duration-150 motion-reduce:transition-none',
          on ? 'bg-accent' : 'bg-line',
        )}
      >
        {busy ? (
          <Loader2
            className={clsx(
              'absolute top-0.5 size-3 animate-spin',
              on ? 'left-3.5 text-[var(--on-accent)]' : 'left-0.5 text-fg',
            )}
          />
        ) : (
          <span
            className={clsx(
              'absolute top-0.5 left-0.5 size-3 rounded-full bg-fg transition-transform duration-150 motion-reduce:transition-none',
              on && 'translate-x-3 bg-[var(--on-accent)]',
            )}
          />
        )}
      </span>
    </SwitchButton>
  )
}
