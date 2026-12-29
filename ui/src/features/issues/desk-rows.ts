import {
  agentName,
  banterAnchor,
  boardColumns,
  closed,
  commentAsked,
  first,
  href,
  itemMovesOf,
  keepPicks,
  landedCheck,
  leaderRuns,
  match,
  openIssueGroups,
  picksOf,
  runGroups,
  setPersistent,
  stageNow,
  stateLabel,
  stateTone,
  STEWARD,
  viewRows,
} from '../../sdk'
import { activity, BOARD_PREFIX, rowWait } from './board'
import {
  decisionBy,
  decisionText,
  DEPUTY_ID,
  deputyEntries,
  dialogueOf,
  levelCostShort,
  levelMark,
  liveRules,
  outcomeOf,
  recheckedOf,
  ROMAN,
  DEPUTY,
  type DeputyBoard,
  type DeputyEntry,
} from './deputy'
import {
  periodText,
  countsText,
  earlierSummaries,
  sinceText,
  stateOf,
  unreadSummary,
  unreadText,
  waitingIn,
  writingSummary,
  type Summary,
} from './deputy-summary'
import { placeCrew } from './hero'
import { openFilesOf } from './issue-card'
import { pullState, type PatrolPull } from './issues'

import type { Board, DeskGroup, DeskItem, DeskLanding, DeskViewRows, IssueRow } from '../../sdk'

export type IssueView = 'open' | 'log' | 'deputy'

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
        return issueItem(i, { state: rowWait(i) ?? doing })
      }),
    },
    {
      id: 'queued',
      title: 'Queued',
      rows: queued.map(i => issueItem(i, { state: rowWait(i, b.steward) ?? stateLabel(i) })),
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
  runGroups<IssueItem>(
    leaderRuns(b, STEWARD).filter(r => match(q, r.item.ref, r.item.title, r.item.state)),
    'starts by itself',
  )

function summaryItem(
  d: DeputyBoard,
  s: Summary,
): Pick<IssueItem, 'ref' | 'typeRef' | 'title' | 'state' | 'tone' | 'at'> {
  if (s.writing)
    return { ref: '•', typeRef: true, title: 'Writing the summary', state: 'writing', tone: 'work', at: s.at }
  if (s !== unreadSummary(d))
    return { ref: periodText(s), title: countsText(s), state: stateOf(s), tone: 'idle', at: s.at }
  const waits = waitingIn(s)
  const state = waits ? waits + ' wait' : ''
  return { ref: '•', typeRef: true, title: sinceText(s), state, tone: waits ? 'you' : 'idle', at: s.at }
}

function deputyItem(d: DeputyBoard, e: DeputyEntry, rules: number): IssueItem {
  const base = { key: e.key, kind: 'deputy' as const, of: e.key, state: '', tone: 'idle' as const, yours: false }
  switch (e.in) {
    case 'summary':
      return { ...base, ...summaryItem(d, e.row) }
    case 'level':
      return { ...base, ref: levelMark(e.row.level), title: '· ' + e.row.does, state: levelCostShort(e.row) }
    case 'rules':
      return { ...base, ref: '', title: `Instructions for the ${agentName(DEPUTY)}`, state: String(rules || '') }
    case 'recheck': {
      const [state, tone] = recheckedOf(d, e.row)
      const title = `${e.row.answer}: ${e.row.title}`
      return { ...base, ref: '#' + e.row.item, title, state, tone, at: e.row.answered || undefined }
    }
    case 'decision': {
      const ask = dialogueOf(d, e.row.ask)
      const [state, tone] = ask ? outcomeOf(ask.outcome) : ['', base.tone]
      return { ...base, ref: '#' + e.row.item, title: decisionText(e.row), state, tone, at: e.row.at }
    }
  }
}

const deputyWords = (e: DeputyEntry) => [
  ...(e.in === 'rules' ? ['rules'] : Object.values(e.row).flatMap((v: unknown) => (typeof v === 'string' ? [v] : []))),
  ...(e.in === 'decision' ? [decisionBy(e.row)] : []),
  ...(e.in === 'recheck' && e.row.filed ? ['#' + e.row.filed] : []),
  ...(e.in === 'summary' ? (e.row.lines ?? []).flatMap(l => [l.text, ...(l.items ?? []).map(id => '#' + id)]) : []),
]

function deputyRows(b: Board, q: string): Groups {
  const d = b.deputy
  const entries = d ? deputyEntries(d) : []
  const rules = liveRules(b.instructions)
  const listed = (of: DeputyEntry[]) =>
    of.flatMap(e => {
      const item = d ? deputyItem(d, e, rules) : undefined
      return item && match(q, item.ref, item.title, item.state, ...deputyWords(e)) ? [item] : []
    })
  const rows = (group: DeputyEntry['in']) => listed(entries.filter(e => e.in === group))
  const summaries = (of: (Summary | undefined)[]) =>
    listed(of.flatMap(s => entries.find(e => e.in === 'summary' && e.row === s) ?? []))
  return [
    { id: 'deputy-summary', title: 'Summary', rows: d ? summaries([unreadSummary(d), writingSummary(d)]) : [] },
    { id: 'deputy-level', title: 'Level', uncounted: true, rows: rows('level') },
    { id: 'deputy-rules', title: 'Rules', uncounted: true, rows: rows('rules') },
    // Its head counts the issues.
    {
      id: 'deputy-checks',
      title: 'Recheck',
      uncounted: true,
      empty: d?.recheck && 'No recheck yet.',
      rows: rows('recheck'),
    },
    { id: 'deputy-decisions', title: 'Decisions', empty: 'No decision yet.', rows: rows('decision') },
    {
      id: 'deputy-summaries',
      title: 'Summaries',
      empty: 'No earlier summary.',
      rows: d ? summaries(earlierSummaries(d)) : [],
    },
  ]
}

const firstGroup = (b: Board) => deputyRows(b, '').find(g => g.rows.length)

const deputyFirst = (b: Board) => firstGroup(b)?.rows[0].key

// The row of the level that is on, with none chosen the first one.
export const deputyEntry = (b: Board) => (b.deputy?.level ? 'level:' + b.deputy.level : deputyFirst(b))

function unreadMark(b: Board): DeskViewRows['mark'] {
  const unread = b.deputy && unreadSummary(b.deputy)
  return unread && { count: 1, tone: 'accent', label: unreadText(unread) }
}

// The desk's left views, `open` showing the closed issues when `done`; a pull request an issue lands counts as that
// issue.
export function issueViews(b: Board, q: string, done = false): Record<IssueView, DeskViewRows<IssueItem>> {
  const open = viewRows(openRows(b, q))
  const shut = viewRows(closedRows(b, q))
  const landing = (b.patrol_pulls ?? []).filter(p => p.issue && match(q, '#' + p.number, p.title, p.author)).length
  const deputy = viewRows(deputyRows(b, q))
  const level = b.deputy ? ROMAN[b.deputy.level] : undefined
  // The tab counts the open issues in both modes.
  const tab = { label: 'issues', yours: open.yours, total: open.total - landing }
  return {
    open: done
      ? { ...shut, ...tab, mode: 'closed', other: { mode: 'open', groups: open.groups } }
      : { ...open, ...tab, mode: 'open', other: { mode: 'closed', groups: shut.groups } },
    log: viewRows(runRows(b, q)),
    // Without a badge the tab shows the total of all rows.
    deputy: { ...deputy, badge: { count: 0, text: level }, mark: unreadMark(b) },
  }
}

// The view, its mode and the group an issue is listed in.
export function placeOf(
  b: Board,
  id: number,
): { view: IssueView; mode?: 'closed'; key: string; group: string } | undefined {
  const key = issueKey(id)
  for (const [mode, groups] of [
    [undefined, openRows(b, '')],
    ['closed', closedRows(b, '')],
  ] as const) {
    const group = groups.find(g => g.rows.some(r => r.key === key))
    if (group) return { view: 'open', mode, key, group: group.id }
  }
  return undefined
}

export const PREFIX = 'desk:issues:'

// Puts the desk's view, its mode and pick on the issue's row, where the desk opens next.
export function keepIssuePick(b: Board, id: number) {
  const at = placeOf(b, id)
  if (!at) return
  const mode = at.mode ?? at.view
  setPersistent(PREFIX + 'view', at.view)
  setPersistent(PREFIX + 'closed', at.mode === 'closed')
  const picks = picksOf(PREFIX)
  if (picks?.[mode]?.key !== at.key) keepPicks(PREFIX, { ...picks, [mode]: { key: at.key, at: 0 } })
}

// Where a `#/issues#ANCHOR` link lands on the desk.
export function landingOf(b: Board, anchor: string): DeskLanding<IssueView> | undefined {
  if (banterAnchor(anchor)) return { href: href('issues', 'banter') + '#' + anchor }
  if (anchor === PULLS_ID) return { view: 'open', flash: anchor }
  if (anchor === DEPUTY_ID) {
    const key = deputyEntry(b)
    const group = key?.startsWith('level:') ? 'deputy-level' : (firstGroup(b)?.id ?? 'deputy-level')
    return { view: 'deputy', key, flash: groupId(group) }
  }
  if (anchor.startsWith(DEPUTY_ID)) {
    const group = deputyRows(b, '').find(g => groupId(g.id) === anchor && (g.rows.length || g.empty))
    const key = group?.rows.at(0)?.key ?? deputyFirst(b)
    return { view: 'deputy', key, flash: group ? anchor : groupId(firstGroup(b)?.id ?? 'deputy-level') }
  }
  if (!anchor.startsWith(BOARD_PREFIX)) return undefined
  const row = /-row-(\d+)$/.exec(anchor)
  if (row) {
    // Undefined until the board brings the issue, so the anchor waits for it.
    const at = placeOf(b, Number(row[1]))
    return at && { view: at.view, mode: at.mode, key: at.key, flash: groupId(at.group) }
  }
  const mode = anchor === groupId('closed') ? 'closed' : undefined
  const groups = mode ? closedRows(b, '') : openRows(b, '')
  return { view: 'open', mode, key: groups.find(g => groupId(g.id) === anchor)?.rows.at(0)?.key, flash: anchor }
}
