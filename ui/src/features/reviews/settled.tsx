import { useEffect, useRef, useState } from 'react'

import {
  Age,
  href,
  mrRef,
  REF,
  reviewCards,
  ruleActed,
  run,
  shortRepo,
  Stamp,
  stateWord,
  Tag,
  ToneText,
  useLoadedBoard,
} from '../../sdk'

import type { ItemView } from '../../sdk'

const DAY = 86400

// A closed review on the Board: `!IID`, title, facts, and Tags for a rule's close (`auto`) and an unseen one (`new`).
export function ReviewLine({ c, fresh }: { c: ItemView; fresh?: boolean }) {
  const state = stateWord(c)
  const to = href('reviews', String(c.id))
  return (
    <li className="min-w-0">
      <div className="relative -mx-3 flex h-7 min-w-0 items-center gap-2 rounded-lg px-3 text-12 hover:bg-hover/50">
        <a href={to} className={REF + ' relative z-10 flex-none hover:underline'}>
          {mrRef(c)}
        </a>
        <a
          data-list-row
          href={to}
          title={c.title}
          className="flex h-7 min-w-0 flex-1 items-center after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset"
        >
          <span className="min-w-0 flex-1 truncate text-mute">{c.title}</span>
        </a>
        <span className="flex flex-none items-center gap-1.5 text-meta whitespace-nowrap text-mute">
          {ruleActed(c) && <Tag tone="claude">auto</Tag>}
          {(fresh || c.extra?.unseen) && <Tag tone="claude">new</Tag>}
          <span className="font-mono">{shortRepo(c.repo)}</span>
          {state && <ToneText tone={state.tone}>{state.text}</ToneText>}
          <Stamp>
            <Age epoch={c.closed ?? c.created} />
          </Stamp>
        </span>
      </div>
    </li>
  )
}

// What the inspector says over what it closed: the last day's count and rule share, the newest one's minutes and title.
export function closedReviewLines(cards: ItemView[], now: number): string[] {
  const recent = cards.filter(c => (c.closed ?? c.created) > now - DAY)
  const last = cards[0]
  const minutes = last?.stats?.minutes ?? 0
  return [
    recent.length
      ? `Closed ${recent.length} review${recent.length === 1 ? '' : 's'} in the last 24 hours, ${recent.filter(ruleActed).length} by a rule`
      : 'Nothing closed in the last 24 hours',
    minutes > 0 ? `Spent ${minutes} minutes on the last one, ${mrRef(last)}` : '',
    last ? `Last closed: ${mrRef(last)} ${last.title}` : '',
  ].filter(Boolean)
}

// The ids unseen when the page opened, sent as seen once; one a rule closes later keeps its mark.
export function useSeenOnOpen(): number[] {
  const b = useLoadedBoard()
  const [opened] = useState(() => reviewCards(b).flatMap(c => (c.extra?.unseen ? [c.id] : [])))
  const sent = useRef(false)
  useEffect(() => {
    if (sent.current || !opened.length) return
    sent.current = true
    void run('review-seen', { ids: opened })
  }, [opened])
  return opened
}
