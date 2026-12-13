import type { ReactNode } from 'react'

import clsx from 'clsx'

import type { Act } from './menu'

type Option<T> = [T, ReactNode, string]

function ModeButton({
  active,
  icon,
  label,
  onClick,
}: {
  active: boolean
  icon: ReactNode
  label: string
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      title={label}
      aria-label={label}
      className={clsx(
        'flex size-7 cursor-pointer items-center justify-center rounded-lg',
        active ? 'bg-hover text-fg' : 'text-mute hover:bg-hover/60 hover:text-fg',
      )}
    >
      {icon}
    </button>
  )
}

export function ModeToggle<T extends string>({
  value,
  onChange,
  options,
}: {
  value: T
  onChange: (v: T) => void
  options: Option<T>[]
}) {
  return (
    <span className="flex items-center gap-1">
      {options.map(([m, icon, label]) => (
        <ModeButton key={m} active={value === m} icon={icon} label={label} onClick={() => onChange(m)} />
      ))}
    </span>
  )
}

// The toggle as head acts: a button per mode, which `⋯` repeats as radio rows.
export function modeActs<T extends string>(value: T, onChange: (v: T) => void, options: Option<T>[]): Act[] {
  return options.map(([m, icon, label]) => ({
    label,
    icon,
    checked: value === m,
    radio: true,
    onSelect: () => onChange(m),
    button: <ModeButton active={value === m} icon={icon} label={label} onClick={() => onChange(m)} />,
  }))
}
