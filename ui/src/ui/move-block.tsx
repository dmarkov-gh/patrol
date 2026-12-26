import type { ReactNode, Ref } from 'react'

import clsx from 'clsx'

import { HEAD_SLOT, HEAD_WIDTH, MemberHead, type Mood } from '../scene/critter'
import { Age } from './marks'

// The `you` ring of a your-move block.
export function MoveFrame({
  id,
  ref,
  className,
  children,
}: {
  id?: string
  ref?: Ref<HTMLDivElement>
  className?: string
  children: ReactNode
}) {
  return (
    <div
      ref={ref}
      id={id}
      data-sub-block="Your move"
      className={clsx(
        'bg-t-soft ring-t t-you min-w-0 rounded-xl px-3 py-2.5 data-[flash]:outline-2 data-[flash]:outline-accent/60 data-[flash]:not-data-framed:outline-offset-0',
        className,
      )}
    >
      {children}
    </div>
  )
}

const GAP = { 2: 'gap-2', 2.5: 'gap-2.5', 3: 'gap-3' }

// The your-move block of every detail page: the author line (head · nick · head · age) over a body indented past the head;
// `bare` draws it inside a frame its page already owns.
export function MoveBlock({
  id,
  critter,
  mood = 'asks',
  nick,
  head,
  at,
  note,
  right,
  bare,
  gap = 2,
  children,
}: {
  id?: string
  critter: { kind: string; name: string }
  mood?: Mood
  nick: ReactNode
  head: ReactNode
  at?: number
  // Drawn after the age.
  note?: ReactNode
  // At the end of the author line, whose height it keeps.
  right?: ReactNode
  bare?: boolean
  gap?: 2 | 2.5 | 3
  children?: ReactNode
}) {
  const body = (
    <>
      <div className="mb-1 flex items-center gap-2 text-12 leading-4" style={{ minHeight: HEAD_SLOT.minHeight }}>
        <span style={HEAD_SLOT} className="flex flex-none items-center justify-center">
          <MemberHead kind={critter.kind} name={critter.name} mood={mood} tone="you" />
        </span>
        <span className="font-medium">{nick}</span>
        <span className="text-faint">·</span>
        <span className="tone font-medium">{head}</span>
        {at ? (
          <>
            <span className="text-faint">·</span>
            <Age epoch={at} className="text-time text-faint" />
          </>
        ) : null}
        {note ? (
          <>
            <span className="text-faint">·</span>
            <span className="min-w-0 flex-1 text-mute">{note}</span>
          </>
        ) : null}
        {right ? <span className="-my-px ml-auto flex flex-none items-center gap-3">{right}</span> : null}
      </div>
      <div className={clsx('flex flex-col', GAP[gap])} style={{ paddingLeft: HEAD_WIDTH + 8 }}>
        {children}
      </div>
    </>
  )
  if (bare)
    return (
      <div id={id} data-sub-block="Your move" className="t-you min-w-0">
        {body}
      </div>
    )
  return <MoveFrame id={id}>{body}</MoveFrame>
}
