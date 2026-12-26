import { X } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'

import { DESK_POPUP } from '../../ui/desk-keys'

const SHOWN = 6

// Picked values as removable chips, the rest filtered by what is typed; `first` leads the list.
export function MultiSelect({
  items,
  picked,
  onPick,
  placeholder,
  render,
  chip = render,
  text = x => x,
  first,
}: {
  items: string[]
  picked: string[]
  onPick: (x: string) => void
  placeholder: string
  render?: (x: string) => ReactNode
  chip?: (x: string) => ReactNode
  text?: (x: string) => string
  first?: string
}) {
  const [q, setQ] = useState('')
  const [open, setOpen] = useState(false)
  const shown = items
    .filter(x => !picked.includes(x) && text(x).toLowerCase().includes(q.trim().toLowerCase()))
    .sort((a, b) => +(b === first) - +(a === first))
    .slice(0, SHOWN)
  const input = useRef<HTMLInputElement>(null)
  const listed = open && shown.length > 0
  useEffect(() => {
    const el = input.current
    if (!el || !listed) return
    const close = (e: Event) => {
      e.preventDefault()
      setOpen(false)
    }
    el.addEventListener(DESK_POPUP, close)
    return () => el.removeEventListener(DESK_POPUP, close)
  }, [listed])
  return (
    <div className="relative">
      <div className="flex min-h-8 flex-wrap items-center gap-1 rounded-md border border-line bg-raised px-1.5 py-1">
        {picked.map(x => (
          <span key={x} className="inline-flex h-6 items-center gap-1 rounded-md bg-hover pr-1 pl-1.5 text-12">
            {chip ? chip(x) : <span className="font-mono">{x}</span>}
            <button
              type="button"
              aria-label={'Remove ' + x}
              onClick={() => onPick(x)}
              className="cursor-pointer text-faint hover:text-fg"
            >
              <X className="size-3" />
            </button>
          </span>
        ))}
        <input
          ref={input}
          value={q}
          onChange={e => {
            setQ(e.target.value)
            setOpen(true)
          }}
          onFocus={() => setOpen(true)}
          onBlur={() => setOpen(false)}
          placeholder={picked.length ? '' : placeholder}
          aria-label={placeholder}
          className="h-6 min-w-24 flex-1 bg-transparent px-1 text-12h outline-none"
        />
      </div>
      {listed && (
        <div
          role="listbox"
          className="absolute top-full right-0 left-0 z-20 mt-1 flex flex-col rounded-lg border border-line bg-raised p-1 shadow-lg"
        >
          {shown.map(x => (
            <button
              key={x}
              type="button"
              role="option"
              aria-selected={false}
              onMouseDown={e => e.preventDefault()}
              onClick={() => {
                onPick(x)
                setQ('')
              }}
              className="flex h-7 cursor-pointer items-center rounded-md px-1.5 text-left text-12h hover:bg-hover"
            >
              {render ? render(x) : <span className="font-mono">{x}</span>}
            </button>
          ))}
          <div className="px-1.5 pt-1 text-time text-faint">{items.length - picked.length} · type to narrow</div>
        </div>
      )}
    </div>
  )
}
