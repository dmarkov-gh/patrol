import {
  banterAnchor,
  boardColumns,
  closed,
  commentAsked,
  first,
  href,
  itemMovesOf,
  landedCheck,
  leaderRuns,
  match,
  openIssueGroups,
  runGroups,
  stageNow,
  stateLabel,
  stateTone,
  STEWARD,
  viewRows,
} from '../../sdk'
import { activity, BOARD_PREFIX, waitWord } from './board'
import {
  decisionBy,
  decisionText,
  DEPUTY_ID,
  deputyEntries,
  dialogueOf,
  levelCostShort,
  levelDoes,
  outcomeOf,
  rulesTitle,
  type DeputyBoard,
  type DeputyEntry,
} from './deputy'
import { placeCrew } from './hero'
import { openFilesOf } from './issue-card'
import { pullState, type PatrolPull } from './issues'

import type { Board, DeskGroup, DeskItem, DeskLanding, DeskViewRows, IssueRow } from '../../sdk'

export type IssueView = 'open' | 'closed' | 'runs' | 'deputy'

export type IssueItem = DeskItem<'issue' | 'pull' | 'run' | 'deputy'>

type Groups = DeskGroup<IssueItem>[]

export const issueKey = (id: number) => 'issue:' + id

const PULLS_ID = 'steward-pulls'

// The anchors other pages link a group by.
export function groupId(group: string): string {
  if (group.startsWith('deputy-')) return DEPUTY_ID + group.slice('deputy'.length)
  return group === 'pulls' ? PULLS_ID : `${BOARD_PREFIX}-${group}`
}

const stepAsks = (b: Board, i: IssueRow) => !closed(i) && itemMovesOf(b, i.id).some(m => m.kind === 'action')

const waits = (b: Board, i: IssueRow) =>
  boardColumns([i]).yours.length > 0 || stepAsks(b, i) || openFilesOf(b, i).length > 0

const wordsOf = (i: IssueRow) => ['#' + i.id, i.text, i.category, i.source, i.state, i.task]

function waitState(b: Board, i: IssueRow) {
  if (i.state === 'asking') return stateLabel(i, b.steward)
  if (commentAsked(i) || stepAsks(b, i)) return 'asks you'
  return openFilesOf(b, i).length ? 'files for you' : stateLabel(i, b.steward)
}

const issueItem = (i: IssueRow, over: Partial<IssueItem>): IssueItem => ({
  key: issueKey(i.id),
  kind: 'issue',
  of: String(i.id),
  ref: '#' + i.id,
  title: first(i.text),
  state: '',
  tone: stateTone(i),
  at: i.at,
  yours: false,
  ...over,
})

function landedItem(i: IssueRow): IssueItem {
  const check = landedCheck(i)
  if (!check) return issueItem(i, { state: i.state })
  if (check.user) return issueItem(i, { state: 'asks you', tone: 'you' })
  return issueItem(i, { state: check.agent, due: check.due })
}

const pullItem = (p: PatrolPull): IssueItem => {
  const { text, tone = 'idle' } = pullState(p)
  return {
    key: 'pull:' + p.number,
    kind: 'pull',
    of: String(p.number),
    ref: '#' + p.number,
    title: p.title,
    state: text,
    tone: p.issue && tone === 'you' ? 'idle' : tone,
    yours: false,
  }
}

function openRows(b: Board, q: string): Groups {
  const listed = b.steward.issues.filter(i => match(q, ...wordsOf(i)))
  const mine = listed.filter(i => waits(b, i))
  const { work, queued, landed } = openIssueGroups(listed.filter(i => !mine.includes(i)))
  const crew = placeCrew(undefined, work, b.sessions)
  const at = (i: IssueRow) => i.ask?.at ?? i.at
  return [
    {
      id: 'yours',
      title: 'Your move',
      tone: 'you',
      empty: 'All clear.',
      rows: mine
        .sort((x, y) => Number(y.state === 'asking') - Number(x.state === 'asking') || at(x) - at(y))
        .map(i =>
          issueItem(i, { state: waitState(b, i), tone: i.flow?.held ? 'fail' : 'you', at: at(i), yours: true }),
        ),
    },
    {
      id: 'work',
      title: 'In work',
      tone: 'work',
      rows: work.map(i => {
        const doing = activity(i, stageNow(i, crew.get(String(i.id)) ?? []))
        return issueItem(i, { state: doing === 'wait' ? waitWord(i) || doing : doing })
      }),
    },
    {
      id: 'queued',
      title: 'Queued',
      rows: queued.map(i =>
        issueItem(i, { state: i.flow?.held_for?.length ? stateLabel(i, b.steward) : waitWord(i) || stateLabel(i) }),
      ),
    },
    { id: 'landed', title: 'Landed', tone: 'work', rows: landed.map(landedItem) },
    {
      id: 'pulls',
      title: 'Pull requests',
      rows: (b.patrol_pulls ?? []).filter(p => match(q, '#' + p.number, p.title, p.author)).map(pullItem),
    },
  ]
}

const closedRows = (b: Board, q: string): Groups => [
  {
    id: 'closed',
    title: 'Closed',
    tone: 'done',
    empty: 'No closed issue.',
    rows: boardColumns(b.steward.issues.filter(i => match(q, ...wordsOf(i)) && !waits(b, i))).closed.map(i =>
      issueItem(i, { state: i.state, at: i.closed_at ?? i.at }),
    ),
  },
]

const runRows = (b: Board, q: string): Groups =>
  runGroups<IssueItem>(leaderRuns(b, STEWARD, true).filter(r => match(q, r.item.ref, r.item.title, r.item.state)))

function deputyItem(d: DeputyBoard, e: DeputyEntry, n: number): IssueItem {
  const base = { key: e.key, kind: 'deputy' as const, of: e.key, state: '', tone: 'idle' as const, yours: false }
  switch (e.in) {
    case 'left':
      return {
        ...base,
        ref: '#' + e.row.item,
        title: e.row.title,
        state: e.row.why,
        at: e.row.at,
      }
    case 'level':
      return { ...base, ref: e.row.level, title: levelDoes(e.row), state: levelCostShort(e.row) }
    case 'standing':
      return { ...base, ref: String(n + 1), title: e.row.decision, at: e.row.at }
    case 'decision': {
      const ask = dialogueOf(d, e.row.ask)
      const [state, tone] = ask ? outcomeOf(ask.outcome) : ['', base.tone]
      return { ...base, ref: '#' + e.row.item, title: decisionText(e.row), state, tone, at: e.row.at }
    }
  }
}

const deputyWords = (e: DeputyEntry) => [
  ...Object.values(e.row).flatMap((v: unknown) => (typeof v === 'string' ? [v] : [])),
  ...(e.in === 'decision' ? [decisionBy(e.row)] : []),
]

function deputyRows(d: DeputyBoard | undefined, q: string): Groups {
  const entries = d ? deputyEntries(d) : []
  const rows = (group: DeputyEntry['in']) =>
    entries
      .filter(e => e.in === group)
      .flatMap((e, n) => {
        const item = d ? deputyItem(d, e, n) : undefined
        return item && match(q, item.ref, item.title, item.state, ...deputyWords(e)) ? [item] : []
      })
  return [
    { id: 'deputy-left', title: 'Left to you', empty: 'Nothing is left to you.', rows: rows('left') },
    { id: 'deputy-level', title: 'Level', rows: rows('level') },
    { id: 'deputy-standing', title: rulesTitle(), empty: 'No rule of yours yet.', rows: rows('standing') },
    { id: 'deputy-decisions', title: 'Decisions', empty: 'No decision yet.', rows: rows('decision') },
  ]
}

export const deputyFirst = (b: Board) => deputyRows(b.deputy, '').find(g => g.rows.length)?.rows[0].key

// The desk's left views; a pull request an issue lands counts as that issue.
export function issueViews(b: Board, q: string): Record<IssueView, DeskViewRows<IssueItem>> {
  const open = viewRows(openRows(b, q))
  const landing = (b.patrol_pulls ?? []).filter(p => p.issue && match(q, '#' + p.number, p.title, p.author)).length
  const deputy = viewRows(deputyRows(b.deputy, q))
  return {
    open: { ...open, total: open.total - landing },
    closed: viewRows(closedRows(b, q)),
    runs: viewRows(runRows(b, q)),
    // Without a badge the tab shows the total of all rows.
    deputy: { ...deputy, badge: { count: 0 }, keys: 'p' },
  }
}

// The view and the group an issue is listed in.
export function placeOf(b: Board, id: number): { view: IssueView; key: string; group: string } | undefined {
  const key = issueKey(id)
  for (const [view, groups] of [
    ['open', openRows(b, '')],
    ['closed', closedRows(b, '')],
  ] as const) {
    const group = groups.find(g => g.rows.some(r => r.key === key))
    if (group) return { view, key, group: group.id }
  }
  return undefined
}

// Where a `#/issues#ANCHOR` link lands on the desk.
export function landingOf(b: Board, anchor: string): DeskLanding<IssueView> | undefined {
  if (banterAnchor(anchor)) return { href: href('issues', 'banter') + '#' + anchor }
  if (anchor === PULLS_ID) return { view: 'open', flash: anchor }
  if (anchor.startsWith(DEPUTY_ID)) {
    const group = deputyRows(b.deputy, '').find(g => groupId(g.id) === anchor)
    const key = group?.rows.at(0)?.key ?? deputyFirst(b)
    return { view: 'deputy', key, flash: group ? anchor : groupId('deputy-left') }
  }
  if (!anchor.startsWith(BOARD_PREFIX)) return undefined
  const row = /-row-(\d+)$/.exec(anchor)
  const at = row && placeOf(b, Number(row[1]))
  if (at) return { view: at.view, key: at.key, flash: groupId(at.group) }
  return { view: anchor === groupId('closed') ? 'closed' : 'open', flash: anchor }
}
