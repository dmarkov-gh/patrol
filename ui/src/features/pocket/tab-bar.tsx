import clsx from 'clsx'

import type { LucideIcon } from 'lucide-react'

// The pocket page's tabs at the screen's bottom. It hides while a textarea inside `group/pocket` has focus.
export function TabBar({
  tabs,
  value,
  onChange,
  label,
}: {
  tabs: { id: string; label: string; icon: LucideIcon; count: number }[]
  value: string
  onChange: (id: string) => void
  label: string
}) {
  return (
    <div
      role="tablist"
      aria-label={label}
      className="fixed inset-x-0 bottom-0 z-10 mx-auto flex w-full max-w-[430px] border-t border-line bg-bg pb-[var(--safe-bottom)] group-has-[textarea:focus]/pocket:hidden"
    >
      {tabs.map(({ id, label: text, icon: Icon, count }) => (
        <button
          key={id}
          type="button"
          aria-label={text}
          aria-current={id === value || undefined}
          className={clsx(
            '-mt-px flex min-h-14 flex-1 cursor-pointer flex-col items-center justify-center gap-1 border-t-2 text-[11px]',
            id === value ? 'border-accent text-accent' : 'border-transparent text-mute',
          )}
          onClick={() => onChange(id)}
        >
          <span className="relative">
            <Icon aria-hidden className="size-5" />
            <span
              className={clsx(
                'absolute -top-1.5 -right-3 min-w-4 rounded-full px-1 text-center text-[10px] leading-4 tabular-nums',
                count ? 't-you badge-t' : 'bg-hover text-mute',
              )}
            >
              {count}
            </span>
          </span>
          {text}
        </button>
      ))}
    </div>
  )
}
