import clsx from 'clsx'
import { FileText } from 'lucide-react'
import { Fragment, isValidElement, useState, type ReactNode } from 'react'

import { refName } from '../lib/board'
import { href, usePanel } from '../lib/route'
import { HEAD_SLOT } from '../scene/critter'
import { Cmd, OpenBtn } from '../ui/cmd'
import { useRecordRow } from '../ui/desk-keys'
import { CtxMark } from '../ui/marks'
import { Actions } from '../ui/menu'
import { RecordLink } from '../ui/record-link'
import { inlineItem, type Inline, type Acts } from './items'
import { MergeTag } from './merge-tag'

import type { TaskRow, Tone } from '../lib/types'

function InlineAct({ a, merging, onMerging }: { a: Inline; merging: boolean; onMerging: (open: boolean) => void }) {
  if (a.merge) return <MergeTag m={a.merge} open={merging} onOpenChange={onMerging} />
  if (a.view) {
    const { title, onOpen } = a.view
    return (
      <button
        type="button"
        title={title}
        aria-label={title}
        data-page-act
        onClick={e => {
          e.stopPropagation()
          onOpen()
        }}
        className="inline-flex size-7 flex-none cursor-pointer items-center justify-center rounded-lg text-mute transition-colors hover:bg-hover hover:text-fg"
      >
        <FileText className="size-3.5" />
      </button>
    )
  }
  if (a.link) {
    const { href: to, title, ci } = a.link
    if (!ci) return <OpenBtn href={to} title={title} />
    return (
      <a
        href={to}
        target="_blank"
        rel="noopener noreferrer"
        title={title}
        data-page-act
        onClick={e => e.stopPropagation()}
        className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-12 text-mute transition-colors hover:bg-hover hover:text-fg"
      >
        CI
      </a>
    )
  }
  if (!a.cmd) return null
  const { label, title, ariaLabel } = a.cmd
  return (
    <Cmd {...a.cmd} label={label ?? undefined} ariaLabel={ariaLabel ?? (typeof label === 'string' ? label : title)} />
  )
}

// The inline acts as buttons, each also first in `⋯` before the menu's rows.
export function ActBar(p: ActBarProps) {
  const [merging, setMerging] = useState(false)
  return <Bar {...p} merging={merging} setMerging={setMerging} />
}

type ActBarProps = { acts: Acts; beforeMenu?: ReactNode }

function Bar({
  acts,
  beforeMenu,
  merging,
  setMerging,
}: ActBarProps & { merging: boolean; setMerging: (open: boolean) => void }) {
  return (
    <Actions
      acts={[
        ...acts.inline.map(a => {
          const item = inlineItem(a, () => setMerging(true))
          return item && { ...item, button: <InlineAct key={a.key} a={a} merging={merging} onMerging={setMerging} /> }
        }),
        ...acts.menu,
      ]}
      before={beforeMenu}
    />
  )
}

// `onOpen` or `to` makes the title a button or link whose hit area is the whole row; links and buttons inside lift above it.
export function RowFrame({
  lead,
  title,
  titleClass,
  children,
  acts,
  end,
  below,
  beforeMenu,
  onOpen,
  to,
  hint,
  active,
  dim,
  compact,
  nowrap,
  head,
  id,
  className,
}: {
  lead: ReactNode
  title?: ReactNode
  titleClass?: string
  children?: ReactNode
  acts?: Acts
  end?: ReactNode
  below?: ReactNode
  beforeMenu?: ReactNode
  onOpen?: () => void
  to?: string
  hint?: string
  active?: boolean
  dim?: boolean
  compact?: boolean
  // The end block stays beside the title at every width, top-aligned with it.
  nowrap?: boolean
  // `lead` is a member head, which gets the head slot's width.
  head?: boolean
  id?: string
  className?: string
}) {
  const panel = usePanel()
  const [merging, setMerging] = useState(false)
  const items = acts && [...acts.inline.map(a => inlineItem(a, () => setMerging(true))), ...acts.menu]
  const mark = useRecordRow({ acts: items?.filter(it => !!it) })
  let target = title
  if (onOpen)
    target = (
      <button
        type="button"
        data-list-row
        title={hint}
        onClick={onOpen}
        className="block w-full cursor-pointer text-left after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset"
      >
        <span
          className={clsx(titleClass?.includes('line-clamp') || compact ? titleClass : ['line-clamp-2', titleClass])}
        >
          {title}
        </span>
      </button>
    )
  else if (to)
    target = (
      <a data-list-row href={to} title={hint} className="after:absolute after:inset-0 after:content-['']">
        {title}
      </a>
    )
  return (
    <div
      {...mark}
      id={id}
      data-act-row
      className={clsx(
        'relative flex min-w-0 gap-y-1.5 border-t border-line transition-colors first:border-t-0 data-[flash]:bg-accent/10 motion-reduce:transition-none',
        panel ? 'gap-x-2 px-3' : 'gap-x-3 px-4',
        compact ? 'flex-nowrap items-center py-1.5' : [nowrap ? 'flex-nowrap' : 'flex-wrap', 'items-start'],
        !compact && (panel ? 'py-2' : 'py-2.5'),
        'phone:flex-wrap',
        (onOpen || to) && 'hover:bg-hover/70',
        active && 'bg-hover',
        dim && 'opacity-60',
        className,
      )}
    >
      <div
        className={clsx(
          'flex min-w-0 flex-1',
          compact || nowrap ? 'basis-0 phone:basis-48' : 'basis-48',
          compact ? 'items-center' : 'items-start',
          panel ? 'gap-2' : 'gap-3',
        )}
      >
        <div
          style={head ? HEAD_SLOT : undefined}
          className={clsx(
            !compact && !head && 'mt-0.5',
            'flex flex-none items-center justify-center',
            !head && 'size-4',
          )}
        >
          {lead}
        </div>
        <div className="min-w-0 flex-1">
          {title != null && (
            <PTitle clamp={!onOpen} className={onOpen ? undefined : titleClass}>
              {target}
            </PTitle>
          )}
          {children}
        </div>
      </div>
      {(acts || end || beforeMenu) && (
        <div
          className={clsx(
            'relative z-10 ml-auto flex flex-none gap-1.5 phone:max-w-full phone:flex-wrap phone:justify-end',
            nowrap ? 'items-start' : 'items-center',
          )}
        >
          {end}
          {acts ? (
            <span data-row-acts className="contents">
              <Bar acts={acts} beforeMenu={beforeMenu} merging={merging} setMerging={setMerging} />
            </span>
          ) : (
            beforeMenu
          )}
        </div>
      )}
      {below && <div className={clsx('min-w-0 basis-full', panel ? 'pl-6' : 'pl-7')}>{below}</div>}
    </div>
  )
}

export const PTitle = ({
  children,
  className,
  clamp = true,
}: {
  children: ReactNode
  className?: string
  clamp?: boolean
}) => (
  <div
    data-act-name=""
    className={clsx(clamp && 'line-clamp-2', 'text-title leading-snug font-medium break-words', className)}
  >
    {children}
  </div>
)

// A Meta item that wraps inline instead of staying whole.
export const Wrap = ({ children }: { children: ReactNode }) => <>{children}</>

export const RefText = ({ name }: { name: string }) => <span className="font-mono">{refName(name)}</span>

export const Meta = ({
  items,
  className,
}: {
  items: (ReactNode | false | null | undefined | '')[]
  className?: string
}) => {
  const list = items.filter(Boolean)
  return list.length ? (
    <div className={clsx('text-meta leading-snug break-words text-mute', className)}>
      {list.map((x, n) => {
        const wrap = isValidElement(x) && x.type === Wrap
        return (
          <Fragment key={n}>
            {n > 0 && (wrap ? ' · ' : ' · ')}
            {wrap ? x : <span className="inline-block max-w-full align-top">{x}</span>}
          </Fragment>
        )
      })}
    </div>
  ) : null
}

export const ToneText = ({ tone, children, title }: { tone?: Tone; children: ReactNode; title?: string }) => (
  <span title={title} className={tone ? clsx('t-' + tone, 'tone') : undefined}>
    {children}
  </span>
)

export const PlannerLabel = ({ t, ctxClass }: { t: TaskRow; ctxClass?: string }) => (
  <>
    Planner{t.workers ? ' +' + t.workers : ''}
    <CtxMark ctx={t.ctx} planner className={ctxClass} />
  </>
)

export const TaskKey = ({ k }: { k?: string }) =>
  k ? (
    <a href={href('task', k)} onClick={e => e.stopPropagation()} className="relative z-10 font-mono text-accent">
      {k}
    </a>
  ) : null

export const Stamp = ({ children }: { children: ReactNode }) => <span className="text-time text-faint">{children}</span>

// #N in a note links to the issue, Q<id> to the message `messageHref` finds; `backtick` text renders as a code chip.
export function Refs({ text, messageHref }: { text: string; messageHref?: (id: number) => string | undefined }) {
  return (
    <>
      {text.split(/(`[^`]+`|#\d+|(?<![\w#&/])Q\d+\b)/).map((part, n) => {
        const to = /^Q\d+$/.test(part) ? messageHref?.(Number(part.slice(1))) : undefined
        if (to) return <RecordLink key={n} kind="message" id={Number(part.slice(1))} href={to} bare />
        if (/^#\d+$/.test(part))
          return (
            <a
              key={n}
              href={href('issues', 'issue', part.slice(1))}
              className="relative z-10 font-mono text-accent hover:underline"
            >
              {part}
            </a>
          )
        if (/^`[^`]+`$/.test(part))
          return (
            <code key={n} className="rounded bg-hover box-decoration-clone px-1 font-mono text-[0.92em]">
              {part.slice(1, -1)}
            </code>
          )
        return <Fragment key={n}>{part}</Fragment>
      })}
    </>
  )
}
