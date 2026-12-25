import {
  banterAnchor,
  closedCards,
  ColAuthor,
  ColCommented,
  ColNew,
  ColPick,
  ColReviewing,
  gateWord,
  href,
  INSPECTOR,
  leaderRuns,
  LevelReview,
  levelOf,
  match,
  mrRef,
  reviewCards,
  ruleActed,
  runGroups,
  shortRepo,
  stateWord,
  viewRows,
} from '../../sdk'
import { PREFIX } from './inspector'

import type { Board, DeskGroup, DeskItem, DeskLanding, DeskViewRows, ItemView } from '../../sdk'

export type ReviewView = 'open' | 'closed' | 'runs'

export type ReviewItem = DeskItem<'review' | 'run'>

type Groups = DeskGroup<ReviewItem>[]

const reviewKey = (id: number) => 'review:' + id

// The anchors other pages link a group by.
export const groupId = (group: string) => `${PREFIX}-${group}`

const found = (q: string) => (c: ItemView) => match(q, mrRef(c), c.title, c.extra?.author, shortRepo(c.repo))

const auto = (c: ItemView, word: string) => (ruleActed(c) ? word + ' · auto' : word)

function workState(c: ItemView): string {
  if (c.run === 'stop') return 'stopped'
  return c.frozen ? 'frozen' : 'reviewing'
}

function moveState(c: ItemView): string {
  if (c.state !== 'asking') return 'waits for you'
  return levelOf(c) === LevelReview ? 'your pick' : 'asks you'
}

const item = (c: ItemView, over: Partial<ReviewItem>): ReviewItem => ({
  key: reviewKey(c.id),
  kind: 'review',
  of: String(c.id),
  ref: mrRef(c),
  title: c.title,
  state: '',
  tone: 'idle',
  at: c.updated,
  yours: false,
  ...over,
})

function openRows(b: Board, q: string): Groups {
  const listed = reviewCards(b)
    .filter(found(q))
    .sort((x, y) => x.id - y.id)
  const inColumn = (...columns: string[]) => listed.filter(c => columns.includes(c.column ?? ''))
  const at = (c: ItemView) => c.ask?.at ?? c.updated
  return [
    {
      id: 'yours',
      title: 'Your move',
      tone: 'you',
      empty: 'All clear.',
      rows: inColumn(ColPick)
        .sort((x, y) => Number(y.state === 'asking') - Number(x.state === 'asking') || at(x) - at(y))
        .map(c => item(c, { state: moveState(c), tone: 'you', at: at(c), yours: true })),
    },
    {
      id: 'work',
      title: 'In work',
      tone: 'work',
      rows: inColumn(ColReviewing).map(c => {
        const state = workState(c)
        return item(c, { state, tone: state === 'reviewing' ? 'work' : 'idle' })
      }),
    },
    {
      id: 'author',
      title: 'Waiting for author',
      rows: inColumn(ColCommented, ColAuthor).map(c =>
        item(c, { state: auto(c, c.column === ColAuthor ? 'author’s move' : 'needs work') }),
      ),
    },
    {
      id: 'queued',
      title: 'Queued',
      rows: inColumn(ColNew).map(c => item(c, { state: gateWord(c) ?? 'queued', at: c.created })),
    },
  ]
}

const closedRows = (b: Board, q: string): Groups => [
  {
    id: 'closed',
    title: 'Closed',
    tone: 'done',
    empty: 'No closed review.',
    rows: closedCards(b)
      .filter(found(q))
      .map(c => {
        const word = stateWord(c)
        return item(c, { state: word?.text ?? '', tone: word?.tone ?? 'idle', at: c.closed ?? c.created })
      }),
  },
]

const runRows = (b: Board, q: string): Groups =>
  runGroups<ReviewItem>(leaderRuns(b, INSPECTOR, true).filter(r => match(q, r.item.ref, r.item.title, r.item.state)))

// The desk's left views.
export const reviewViews = (b: Board, q: string): Record<ReviewView, DeskViewRows<ReviewItem>> => ({
  open: viewRows(openRows(b, q)),
  closed: viewRows(closedRows(b, q)),
  runs: viewRows(runRows(b, q)),
})

// The view and the group a review is listed in.
export function placeOf(b: Board, id: number): { view: ReviewView; key: string; group: string } | undefined {
  const key = reviewKey(id)
  for (const [view, groups] of [
    ['open', openRows(b, '')],
    ['closed', closedRows(b, '')],
  ] as const) {
    const group = groups.find(g => g.rows.some(r => r.key === key))
    if (group) return { view, key, group: group.id }
  }
  return undefined
}

// Where a `#/reviews#ANCHOR` link lands on the desk.
export function landingOf(b: Board, anchor: string): DeskLanding<ReviewView> | undefined {
  if (banterAnchor(anchor)) return { href: href('reviews', 'banter') + '#' + anchor }
  const row = /^(?:review|.*-row)-(\d+)$/.exec(anchor)
  const at = row && placeOf(b, Number(row[1]))
  if (at) return { view: at.view, key: at.key, flash: groupId(at.group) }
  if (!anchor.startsWith(PREFIX)) return undefined
  return { view: anchor === groupId('closed') ? 'closed' : 'open', flash: anchor }
}
