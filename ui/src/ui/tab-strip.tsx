import type { KeyboardEvent, ReactNode } from 'react'

import clsx from 'clsx'
import { motion } from 'motion/react'
import { useEffect, useRef } from 'react'

import { useAnchor, usePanel } from '../lib/route'
import { useEdges } from './scroll-fade'

import type { Tone } from '../lib/types'
import type { LucideIcon } from 'lucide-react'

export type TabItem = {
  id: string
  label: string
  icon?: LucideIcon
  count?: ReactNode
  tone?: Tone
}

const FADE = '1.5rem'

// A detail page's one-line tab strip. A `count` field (even '') reserves its slot from the first render.
export function TabStrip({
  tabs,
  value,
  onChange,
  label,
  onAnchor,
  flush,
}: {
  tabs: TabItem[]
  value: string | undefined
  onChange: (id: string) => void
  label?: string
  onAnchor?: (anchor: string) => string | undefined
  // Aligns the first tab's text with the container's content edge.
  flush?: boolean
}) {
  const panel = usePanel()
  const { ref, left, right } = useEdges()
  const strip = useRef<HTMLDivElement | null>(null)
  const setRef = (el: HTMLDivElement | null) => {
    strip.current = el
    ref(el)
  }
  const anchor = useAnchor()
  useEffect(() => {
    const id = anchor && onAnchor?.(anchor)
    if (id && id !== value) onChange(id)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [anchor])

  const selected = tabs.some(t => t.id === value) ? value : tabs[0]?.id
  useEffect(() => {
    const el = strip.current
    if (!el) return
    // scrollIntoView would scroll the page too and undo an anchor landing.
    const show = () => {
      const tab = el.querySelector('[aria-current]')
      if (!tab) return
      const box = el.getBoundingClientRect()
      const at = tab.getBoundingClientRect()
      const pad = parseFloat(getComputedStyle(el).scrollPaddingLeft) || 0
      const before = at.left - box.left - pad
      const after = at.right - box.right + pad
      if (before < 0) el.scrollLeft += before
      else if (after > 0) el.scrollLeft += Math.min(after, before)
    }
    const ro = new ResizeObserver(show)
    ro.observe(el)
    for (const c of el.children) ro.observe(c)
    return () => ro.disconnect()
  }, [value, tabs.length])

  const focusTab = (i: number) => strip.current?.querySelectorAll<HTMLButtonElement>('button')[i]?.focus()
  // In Bridge the arrows only pick a tab for Enter, and at the strip's end they are the page's.
  const pickTab = (e: KeyboardEvent<HTMLButtonElement>, at: number) => {
    if (e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return
    const jump: Record<string, number> = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 }
    const next = jump[e.key]
    if (next === undefined || !(next in tabs)) return
    e.preventDefault()
    focusTab(next)
  }
  const onKeyDown = (e: KeyboardEvent<HTMLButtonElement>, i: number) => {
    if (!panel) return pickTab(e, i)
    const at = tabs.findIndex(t => t.id === selected)
    const n = tabs.length
    const jump: Record<string, number> = { ArrowRight: (at + 1) % n, ArrowLeft: (at - 1 + n) % n, Home: 0, End: n - 1 }
    const next = jump[e.key]
    if (next === undefined || n === 0) return
    e.preventDefault()
    onChange(tabs[next].id)
    focusTab(next)
  }

  return (
    <div data-sub-block={label ?? 'Tabs'} className={clsx('border-b border-line', !flush && 'px-1')}>
      <div
        ref={setRef}
        role="tablist"
        aria-label={label}
        className={clsx(
          'flex scroll-px-6 [scrollbar-width:none] items-center gap-0.5 overflow-x-auto [&::-webkit-scrollbar]:hidden',
          flush && '-ml-2',
        )}
        style={
          left || right
            ? {
                maskImage: `linear-gradient(to right, ${left ? `transparent, #000 ${FADE}` : '#000'}, ${right ? `#000 calc(100% - ${FADE}), transparent` : '#000'})`,
              }
            : undefined
        }
      >
        {tabs.map(({ id, label: text, icon: Icon, count, tone }, i) => {
          const on = value === id
          return (
            <button
              key={id}
              type="button"
              tabIndex={selected === id ? 0 : -1}
              aria-label={text}
              aria-current={on ? 'true' : undefined}
              onClick={() => onChange(id)}
              onKeyDown={e => onKeyDown(e, i)}
              onFocus={e => e.currentTarget.scrollIntoView({ inline: 'nearest', block: 'nearest' })}
              className={clsx(
                'relative flex h-9 flex-none cursor-pointer items-center gap-1.5 px-2 text-body whitespace-nowrap',
                on ? 'font-medium text-fg' : 'text-mute hover:text-fg',
              )}
            >
              {Icon && <Icon className="size-3.5" />}
              <span className="grid">
                <span className="invisible col-start-1 row-start-1 font-medium" aria-hidden>
                  {text}
                </span>
                <span className="col-start-1 row-start-1">{text}</span>
              </span>
              {count !== undefined && (
                <span
                  className={clsx(
                    'inline-block min-w-[2ch] text-time tabular-nums',
                    tone ? `t-${tone} tone` : 'text-faint',
                  )}
                >
                  {count}
                </span>
              )}
              {on && (
                <motion.span
                  layoutId="tab-underline"
                  className="absolute right-2 bottom-0 left-2 h-0.5 rounded bg-accent"
                />
              )}
            </button>
          )
        })}
      </div>
    </div>
  )
}
