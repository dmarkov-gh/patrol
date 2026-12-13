import { ChevronDown, ChevronUp } from 'lucide-react'
import { useLayoutEffect, useRef, useState } from 'react'

import { asCall, Cmd, href, PAGE_COMMANDS, recordHref, shortTarget, useEdges } from '../../sdk'

import type { ItemView, Outcome } from '../../sdk'

type Target = { label: string; href?: string }

// tracker.TaskKey in Go.
const TASK_KEY = /^([A-Z][A-Z0-9]+-\d+|NOTASK-[a-z0-9-]+)$/

export function outcomeTarget(o: Outcome, cards: ItemView[]): Target | null {
  const t = o.target
  if (!t || t === o.cmd) return null
  const call = asCall(o.cmd)
  const fields: readonly { kind: string }[] = call ? PAGE_COMMANDS[call.cmd] : []
  const kind = fields.at(0)?.kind
  const num = /^\d+$/.test(t)
  const issue = { label: '#' + t, href: href('issues', 'issue', t) }
  if (kind === 'task') return { label: t, href: href('task', t) }
  if (kind === 'mr') return { label: shortTarget(t), href: recordHref('mr', t) }
  if (kind === 'id' && num && o.cmd.startsWith('issue-')) return issue
  if (kind === 'item' || o.cmd === 'item-resume' || o.cmd === 'item-accept' || o.cmd === 'force') {
    if (TASK_KEY.test(t)) return { label: t, href: href('task', t) }
    if (num && cards.some(c => String(c.id) === t && c.kind === 'issue')) return issue
  }
  return { label: num ? '#' + t : t }
}

const FADE = '2rem'

function FullError({ text }: { text: string }) {
  const { ref, top, bottom } = useEdges()
  const mask = `linear-gradient(to bottom, ${top ? `transparent, #000 ${FADE}` : '#000'}, ${bottom ? `#000 calc(100% - ${FADE}), transparent` : '#000'})`
  return (
    <div
      ref={ref}
      role="presentation"
      className="max-h-40 overflow-y-auto break-words whitespace-pre-wrap"
      style={{ maskImage: mask, WebkitMaskImage: mask }}
      onClick={e => e.stopPropagation()}
    >
      {text}
    </div>
  )
}

export function OutcomeToast({
  outcome: { cmd, error },
  target,
  open,
  onToggle,
}: {
  outcome: Outcome
  target: Target | null
  open: boolean
  onToggle: () => void
}) {
  const line = useRef<HTMLDivElement>(null)
  const [cut, setCut] = useState(false)
  useLayoutEffect(() => {
    const el = line.current
    if (!el) return
    const measure = () => setCut(el.scrollWidth > el.clientWidth)
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [open, error])
  return (
    <div className="flex w-full min-w-0 items-start gap-2">
      <div className="min-w-0 flex-1">
        <div className="break-words">
          {error ? cmd : cmd + ' failed'}
          {target && ' '}
          {target?.href ? (
            <a href={target.href} className="font-mono underline">
              {target.label}
            </a>
          ) : (
            target && <span className="font-mono">{target.label}</span>
          )}
        </div>
        {error &&
          (open ? (
            <FullError text={error} />
          ) : (
            <div ref={line} className="truncate">
              {error}
            </div>
          ))}
      </div>
      {error && (open || cut) && (
        <Cmd
          cmd=""
          local
          onPress={onToggle}
          icon={open ? <ChevronUp className="size-3.5" /> : <ChevronDown className="size-3.5" />}
          title={open ? 'Show less' : 'Show all'}
          className="flex-none"
        />
      )}
    </div>
  )
}
