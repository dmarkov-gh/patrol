import clsx from 'clsx'
import { ArrowRight, Check, ChevronRight, Gavel, Power } from 'lucide-react'
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react'

import {
  Age,
  agentName,
  Cmd,
  Critter,
  Empty,
  goHash,
  href,
  kilo,
  Meta,
  oneOf,
  recordKey,
  Section,
  ServerCmd,
  setPersistent,
  ShowMore,
  Spot,
  spotOf,
  ToneText,
  useAnchorFlash,
  useBoardKey,
  useFold,
  useNow,
  usePersistent,
  useShown,
} from '../../sdk'
import {
  periodText,
  earlierSummaries,
  EarlierSummaries,
  isUnread,
  NewSummary,
  sinceText,
  SummaryReport,
  UnreadMark,
  unreadSummary,
  unreadText,
  WritingNote,
  type Summary,
} from './deputy-summary'
import { ChipScroll } from './stage'

import type { Board, DeskItem, GridSpot, MenuItem, Pose, StandIn, Tone } from '../../sdk'

export const DEPUTY = 'deputy'
// The anchor of the deputy: Lookout's block and the desk's view.
export const DEPUTY_ID = 'steward-deputy'

export type DeputyBoard = NonNullable<Board['deputy']>
type Level = DeputyBoard['levels'][number]
type Dialogue = NonNullable<DeputyBoard['history']>[number]
type Decision = NonNullable<DeputyBoard['decisions']>[number]
type Recheck = NonNullable<DeputyBoard['recheck']>
type Rechecked = NonNullable<Recheck['rows']>[number]

// A row of the deputy by the group it stands in.
export type DeputyEntry =
  | { in: 'level'; key: string; row: Level }
  | { in: 'rules'; key: string } // leads to the instructions of its target
  | { in: 'recheck'; key: string; row: Rechecked }
  | { in: 'decision'; key: string; row: Decision }
  | { in: 'summary'; key: string; row: Summary }

type Told = Exclude<DeputyEntry, { in: 'summary' }>

const askKey = (r: { id?: number; ask?: number }) => (r.ask ? String(r.ask) : `record-${r.id}`)

export const deputyEntries = (d: DeputyBoard): DeputyEntry[] => [
  ...d.levels.map((row): DeputyEntry => ({ in: 'level', key: 'level:' + row.level, row })),
  { in: 'rules', key: 'rules' },
  ...(d.recheck?.rows ?? []).map((row): DeputyEntry => ({ in: 'recheck', key: 'recheck:' + row.item, row })),
  ...(d.decisions ?? []).map((row): DeputyEntry => ({ in: 'decision', key: 'decision:' + askKey(row), row })),
  ...(d.summaries ?? []).map((row): DeputyEntry => ({ in: 'summary', key: 'summary:' + row.id, row })),
]

export const dialogueOf = (d: DeputyBoard, ask?: number) => (ask ? d.history?.find(h => h.ask === ask) : undefined)

const LEVELS = ['off', '1', '2', '3'] as const
const OFF = 'off'

export const ROMAN: Partial<Record<string, string>> = { '1': 'I', '2': 'II', '3': 'III' }
export const levelMark = (level: string) => ROMAN[level] ?? level

const isOn = (d: DeputyBoard, level: string) => d.level === level
const rankOf = (level: string) => Number(level) || 0

// More answers without the user than now: it asks for a second press.
const raises = (d: DeputyBoard, level: string) => rankOf(level) > rankOf(d.level)

const levelWord = (level: string) => (level === OFF ? OFF : 'level ' + level)
const stateWord = (d: DeputyBoard) => (d.level ? levelWord(d.level) : 'not set')

const levelCost = (l: Level) => {
  if (l.level === OFF) return ''
  return l.measured ? `≈${kilo(l.tokens ?? 0)} tokens a day` : 'tokens not measured yet'
}

// The cost in a narrow cell.
export const levelCostShort = (l: Level) => {
  if (l.level === OFF) return ''
  return l.measured ? `≈${kilo(l.tokens ?? 0)}/day` : 'not measured'
}

const OUTCOME: Record<string, [string, Tone]> = {
  open: ['open', 'idle'],
  landed: ['landed', 'done'],
  reworked: ['reworked', 'fail'],
  otherwise: ['you chose otherwise', 'idle'],
  closed: ['closed', 'idle'],
}
export const outcomeOf = (o: string): [string, Tone] => (Object.hasOwn(OUTCOME, o) ? OUTCOME[o] : [o, 'idle'])

const HIDDEN = 'hidden until you answer'

const MADE: Record<string, string> = {
  did: 'answered',
  would: 'would answer',
  left: 'left to you',
  held: 'held for you',
  closed: 'verdict hidden, the ask closed without your answer',
}
// The words an act has of its own.
const ACT_MADE: Record<string, string> = {
  'retry did': 'retried a stalled step',
  'retry would': 'would retry a stalled step',
  'idle would': 'would leave to you',
}

const madeOf = (act: string, outcome: string) => {
  const own = `${act} ${outcome}`
  if (Object.hasOwn(ACT_MADE, own)) return ACT_MADE[own]
  return Object.hasOwn(MADE, outcome) ? MADE[outcome] : outcome
}

const JUDGING = 'judging now'

const isJudging = (x: Decision) => x.outcome === 'judged' && !x.pick && !x.result

function verdictOf(x: Decision): string {
  if (x.hidden) return 'verdict ' + HIDDEN
  return isJudging(x) ? JUDGING : 'verdict ' + (x.result || x.pick)
}

const BY_RULE = 'by rule'
const isRuled = (outcome?: string) => outcome === 'did' || outcome === 'would'

export function decisionText(x: Decision): string {
  const lead = x.step ? x.step + ': ' : ''
  if (x.outcome === 'judged') return lead + verdictOf(x)
  if (!x.pick) return lead + madeOf(x.act, x.outcome)
  // A verdict on an ask left or held is no answer.
  if (!isRuled(x.outcome)) return `${lead}${madeOf(x.act, x.outcome)}, verdict ${x.pick}`
  return lead + (x.outcome === 'would' ? 'would answer ' : '') + x.pick
}

// Who a decision stands on, with its tokens; `named` is the approver the caller has named already.
export function decisionBy(x: Decision, named?: string): string {
  const ruled = x.act !== 'idle' && isRuled(x.outcome) ? BY_RULE : ''
  const by = x.by?.length
    ? x.by
        .filter(a => a !== named)
        .map(agentName)
        .join(', ')
    : ruled
  return [by, x.tokens ? kilo(x.tokens) : ''].filter(Boolean).join(' · ')
}

const askedOf = (x: Dialogue) => [...new Set((x.verdicts ?? []).map(v => v.approver))]

const answerOf = (x: Dialogue) => x.answer || (x.answered ? 'your own words' : 'no answer yet')

const isLeft = (x: Dialogue) => x.told === 'left' || x.told === 'held'

// What took an ask no approver judged.
const unjudged = (x: Dialogue) => {
  if (x.grounds === BY_RULE || isRuled(x.told)) return BY_RULE
  return isLeft(x) ? madeOf('answer', x.told ?? '') : ''
}

type Verdict = NonNullable<Dialogue['verdicts']>[number]

// The model is no part of a hidden verdict.
const verdictText = (v: Verdict, outcome: string) => [verdictSaid(v, outcome), v.model].filter(Boolean).join(' · ')

function verdictSaid(v: Verdict, outcome: string): string {
  if (v.hidden && outcome === 'closed') return 'hidden: the ask closed without your answer'
  if (!v.ended) return v.hidden ? `${JUDGING}, ${HIDDEN}` : JUDGING
  if (v.hidden) return HIDDEN
  return [v.result, v.pick, v.reason || v.note].filter(Boolean).join(' · ')
}

function answeredBy(x: Dialogue): string {
  if (!x.answered) return ''
  const who = x.by === DEPUTY ? ['the deputy', x.grounds].filter(Boolean).join(', ') : 'you'
  return [who, x.text].filter(Boolean).join(' · ')
}

const GUARD = 'guard'

// What guard said of an issue; an unanswered one waits, or is lost once the messages about it ran out.
export function recheckedOf(d: DeputyBoard, x: Rechecked): [string, Tone] {
  if (!x.answered) return d.recheck?.lost ? ['no answer', 'fail'] : ['waits for ' + agentName(GUARD), 'work']
  const faults = [!x.right && 'wrong', x.widened && 'widened rights'].filter(Boolean).join(', ')
  return faults ? [faults, 'fail'] : ['right', 'done']
}

const countedText = (r: Recheck) => `${r.counted} of ${r.of} counted`

// The newest recheck in a head: its results and what it waits for, or before the first one the issues counted.
export function RecheckState({ r }: { r: Recheck }) {
  if (!r.rows?.length) return countedText(r)
  return (
    <Meta
      items={[
        !!r.checked && r.checked + ' rechecked',
        !!r.checked && (
          <ToneText key="wrong" tone={r.wrong ? 'fail' : undefined}>
            {r.wrong ?? 0} wrong
          </ToneText>
        ),
        !!r.widened && (
          <ToneText key="widened" tone="fail">
            {r.widened} widened rights
          </ToneText>
        ),
        !!r.waiting && (
          <span key="waiting">
            {r.waiting} {r.waiting === 1 ? 'waits' : 'wait'} for {agentName(GUARD)} <Age epoch={r.sent ?? 0} />
          </span>
        ),
        !!r.lost && (
          <ToneText key="lost" tone="fail">
            {r.lost} with no answer
          </ToneText>
        ),
      ]}
    />
  )
}

const FRESH = 60 // seconds a new answer shows on the critter

type Look = { name: string; mood: Pose; tone?: Tone }

const ASLEEP: Look = { name: OFF, mood: 'idle', tone: 'idle' }

// The critter's name carries its level, then the moment it plays (`DeputyProp`).
const lookAs = (level: string, moment?: 'judging' | 'verdict' | 'rework'): Look => {
  if (moment === 'verdict') return { name: level + ' verdict', mood: 'waits', tone: 'done' }
  if (moment) return { name: `${level} ${moment}`, mood: 'busy', tone: 'work' }
  return level === OFF ? ASLEEP : { name: level, mood: 'waits' }
}

const nowName = (d: DeputyBoard) => d.level || OFF

// What keeps the deputy busy: an ask it judges, or an answer still fresh.
function momentNow(d: DeputyBoard, now: number) {
  if (nowName(d) === OFF) return undefined
  if (d.judging?.length) return 'judging'
  const fresh = d.decisions?.find(x => x.act === 'answer' && x.outcome === 'did' && now - x.at < FRESH)
  if (!fresh) return undefined
  return dialogueOf(d, fresh.ask)?.outcome === 'reworked' ? 'rework' : 'verdict'
}

export const deputyLook = (d: DeputyBoard, now: number): Look => lookAs(nowName(d), momentNow(d, now))

const Portrait = ({ look, size }: { look: Look; size: number }) => (
  <Critter kind={DEPUTY} name={look.name} mood={look.mood} tone={look.tone} size={size} />
)

// One row per issue it judges.
const judged = (d: DeputyBoard) => [...new Map((d.judging ?? []).map(r => [r.item, r])).values()]

const judges = (d: DeputyBoard) =>
  judged(d)
    .map(r => '#' + r.item)
    .join(', ')

function restText(d: DeputyBoard) {
  if (!d.level) return 'no level chosen, off until you choose one'
  return d.level === OFF ? 'asleep, every ask is yours' : ''
}

const doings = (d: DeputyBoard) =>
  [restText(d), judges(d) && 'judges ' + judges(d)].filter(Boolean).join(' · ') || 'nothing to judge'

function Doing({ d, children }: { d: DeputyBoard; children?: ReactNode }) {
  const [judging, rest] = [judges(d), restText(d)]
  return <Meta items={[rest, judging && 'judges ' + judging, !rest && !judging && 'nothing to judge', children]} />
}

const shortState = (d: DeputyBoard) => stateWord(d).replace('level', 'lv')

const deputyHref = () => href('issues') + '#' + DEPUTY_ID

function deputyTip(d: DeputyBoard) {
  const unread = unreadSummary(d)
  const body = [doings(d), unread && unreadText(unread)].filter(Boolean).join(' · ')
  return `${agentName(DEPUTY)} · ${stateWord(d)}\n\n${body}`
}

const STAND_MS = 6000
const REPLAY_S = 600 // seconds a verdict not yet shown still plays
const PLAYED = 'deputy:played'

type Answered = { key: string; at: number; moment: 'verdict' | 'rework' }

const answersOf = (d: DeputyBoard): Answered[] =>
  (d.decisions ?? [])
    .filter(x => x.act === 'answer' && x.outcome === 'did')
    .map(x => {
      const moment = dialogueOf(d, x.ask)?.outcome === 'reworked' ? 'rework' : 'verdict'
      return { key: `${askKey(x)} ${moment}`, at: x.at, moment }
    })

const markPlayed = (rows: Answered[]) =>
  setPersistent(
    PLAYED,
    rows.map(r => r.key),
  )

const subscribeVisible = (l: () => void) => {
  document.addEventListener('visibilitychange', l)
  return () => document.removeEventListener('visibilitychange', l)
}
const pageVisible = () => document.visibilityState === 'visible'

// The deputy in the leader's place on the hero for a moment after a verdict or rework not yet shown on a visible page;
// what the first board ever holds plays nothing.
export function useDeputyStandIn(d: DeputyBoard | undefined): StandIn | undefined {
  const now = useNow(5000) / 1000
  const visible = useSyncExternalStore(subscribeVisible, pageVisible)
  const [played] = usePersistent<string[] | null>(PLAYED, null)
  const rows = d ? answersOf(d) : []
  const current = useRef(rows)
  useEffect(() => {
    current.current = rows
  })
  const first = !!d && !played
  useEffect(() => {
    if (first) markPlayed(current.current)
  }, [first])
  const due = rows.filter(r => played && !played.includes(r.key) && now - r.at < REPLAY_S)
  const next = visible && d && nowName(d) !== OFF ? due.sort((a, b) => b.at - a.at)[0] : undefined
  const key = next?.key
  useEffect(() => {
    if (!key) return
    const t = setTimeout(() => markPlayed(current.current), STAND_MS)
    return () => clearTimeout(t)
  }, [key])
  if (!next || !d) return undefined
  const look = lookAs(nowName(d), next.moment)
  const mascot = (size: number) => <Portrait look={look} size={size} />
  return { who: DEPUTY, tip: deputyTip(d), href: deputyHref(), mascot }
}

// The deputy in the folded hero's row: its critter at 28px and its level. It opens the deputy. An unread summary marks
// the critter's corner, here and in the spot.
export function DeputyTile({ d }: { d: DeputyBoard }) {
  const look = deputyLook(d, useNow(5000) / 1000)
  const tip = deputyTip(d)
  return (
    <a
      href={deputyHref()}
      title={tip}
      aria-label={tip.replaceAll('\n\n', ' · ')}
      className="flex w-fit items-center gap-2.5 rounded-lg px-1 transition-colors hover:bg-hover"
    >
      <span className="relative w-7 flex-none [&_svg]:h-auto [&_svg]:w-full">
        <Portrait look={look} size={48} />
        {unreadSummary(d) && <UnreadMark className="-top-0.5 -right-1.5" />}
      </span>
      <span className="text-12 whitespace-nowrap text-mute">{shortState(d)}</span>
    </a>
  )
}

function DeputyNode({ d, item }: { d: DeputyBoard; item?: number }) {
  const look = deputyLook(d, useNow(5000) / 1000)
  const tip = deputyTip(d)
  const judging = judged(d)
  const chips = judging.filter(r => r.item !== item)
  return (
    <Spot
      icon={Gavel}
      label={agentName(DEPUTY)}
      text={judging.length ? 'judging' : 'new summary'}
      href={deputyHref()}
      slim
    >
      <a
        href={deputyHref()}
        title={tip}
        aria-label={tip.replaceAll('\n\n', ' · ')}
        className="relative size-7.5 flex-none rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
      >
        <Portrait look={look} size={30} />
        {unreadSummary(d) && <UnreadMark className="-top-0.5 -right-1.5" />}
      </a>
      <ChipScroll>
        {chips.map(r => (
          <a
            key={r.item}
            href={href('issues', 'issue', String(r.item))}
            title={r.title}
            className="rounded border border-line bg-panel px-1 font-mono text-time leading-[16px] text-accent shadow-sm"
          >
            #{r.item}
          </a>
        ))}
      </ChipScroll>
    </Spot>
  )
}

// The deputy's spot on the steward's scene while it judges or holds an unread summary, on the scene of `item` only while
// it judges that issue; none at off.
export function deputySpot(d: DeputyBoard, item?: number): GridSpot | undefined {
  const busy = item === undefined ? !!d.judging?.length : !!d.judging?.some(r => r.item === item)
  const there = busy || (item === undefined && !!unreadSummary(d))
  if (nowName(d) === OFF || !there) return undefined
  const node = <DeputyNode key="deputy" d={d} item={item} />
  // The Issues hero's folded row draws `DeputyTile` instead of a chip; an item's row has only the chip.
  const chip = { text: 'judging' }
  return { ...spotOf('deputy', node, { label: agentName(DEPUTY), busy, chip }), noChip: item === undefined }
}

// The instruction target of the user's rules for the deputy.
const RULES = 'issues.deputy'
export const OPEN_RULES = 'Open Instructions'

const rulesHref = () => href('patrol', 'instructions')
const pickRules = () => setPersistent('patrol:instructions:target-id', RULES)
export const liveRules = (list: Board['instructions']) =>
  list.filter(w => w.target === RULES && (w.state === 'on' || w.state === 'off-asked')).length

const i = 'size-3.5'

// What a row of the desk's view runs: a level turns on, the issue or the rules open, an unread summary is marked read.
export function deputyActs(d: DeputyBoard, e: DeputyEntry, open: (item: number) => void): MenuItem[] {
  if (e.in === 'summary') {
    if (!isUnread(e.row)) return []
    return [{ label: 'Read', icon: <Check className={i} />, cmd: 'deputy-summary-read', args: { id: e.row.id } }]
  }
  if (e.in === 'level') {
    const level = oneOf(LEVELS, e.row.level)
    if (!level || isOn(d, level)) return []
    const label = level === OFF ? 'Turn off' : 'Turn on ' + levelWord(levelMark(level))
    const confirm = raises(d, level) ? label + '?' : undefined
    return [{ label, icon: <Power className={i} />, cmd: 'deputy', args: { level }, confirm, safe: true }]
  }
  if (e.in === 'rules') {
    const onSelect = () => {
      pickRules()
      goHash(rulesHref())
    }
    const icon = recordKey('⏎') || <ArrowRight className={i} />
    return [{ label: OPEN_RULES, icon, tone: 'accent', onSelect, leaves: true }]
  }
  const goTo = (id: number): MenuItem => ({
    label: `Go to #${id}`,
    icon: <ArrowRight className={i} />,
    onSelect: () => open(id),
    leaves: true,
  })
  return [goTo(e.row.item), ...(e.in === 'recheck' && e.row.filed ? [goTo(e.row.filed)] : [])]
}

const Facts = ({ rows }: { rows: [string, ReactNode][] }) => (
  <dl className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-12h">
    {rows.map(([name, value], n) => (
      <div key={name + n} className="contents">
        <dt className="text-mute">{name}</dt>
        <dd className="min-w-0 break-words">{value}</dd>
      </div>
    ))}
  </dl>
)

function dialogueFacts(x: Dialogue): [string, ReactNode][] {
  const [word, tone] = outcomeOf(x.outcome)
  const verdicts = x.verdicts ?? []
  return [
    ['Ask', [x.step, x.question].filter(Boolean).join(' · ')],
    ['Asked', askedOf(x).map(agentName).join(', ') || ['nobody', unjudged(x)].filter(Boolean).join(': ')],
    ...verdicts.flatMap((v): [string, ReactNode][] => [
      [verdicts.length > 1 ? 'Verdict ' + agentName(v.approver) : 'Verdict', verdictText(v, x.outcome)],
      ...(v.facts ?? []).map((f): [string, ReactNode] => [
        '',
        <span key={f.path + f.fact}>
          <span className="font-mono text-mute">{f.path}</span> {f.fact}
        </span>,
      ]),
    ]),
    ['Answer', [answerOf(x), answeredBy(x)].filter(Boolean).join(' · ')],
    ['Tokens', kilo(x.tokens ?? 0)],
    [
      'Outcome',
      <ToneText key="outcome" tone={tone}>
        {word}
      </ToneText>,
    ],
  ]
}

const levelFacts = (d: DeputyBoard): [string, ReactNode][] => [
  ...d.levels.map((l): [string, ReactNode] => [
    levelWord(levelMark(l.level)),
    [l.does, levelCost(l), isOn(d, l.level) && 'on now'].filter(Boolean).join(' · '),
  ]),
  [
    'Always you',
    'the short list: files agents may only propose, config.yml, CI and hooks, files outside git, code that grants rights, the deputy itself. ' +
      'Also this level, a migration that alters or drops, a change that switches off a rights test, a conflict, checks not passed, your own approval and a gate replay',
  ],
]

const momentOf = (outcome: string) => {
  if (outcome === 'reworked') return 'rework'
  return outcome === 'landed' || outcome === 'did' ? 'verdict' : undefined
}

type Head = { text: string; look: Look; meta: ReactNode[]; facts: [string, ReactNode][] }

function headOf(d: DeputyBoard, e: Told): Head {
  const level = nowName(d)
  const factsOf = (r: { ask?: number; step?: string; question?: string }): [string, ReactNode][] => {
    const x = dialogueOf(d, r.ask)
    if (x) return dialogueFacts(x)
    const ask = [r.step, r.question].filter(Boolean).join(' · ')
    return ask ? [['Ask', ask]] : []
  }
  switch (e.in) {
    case 'level':
      return {
        text: e.row.does,
        look: lookAs(e.row.level),
        meta: [
          levelCost(e.row),
          isOn(d, e.row.level) && 'on now',
          raises(d, e.row.level) && 'a second press turns it on',
        ],
        facts: levelFacts(d),
      }
    case 'rules':
      return {
        text: `The ${agentName(DEPUTY)}’s rules are instructions`,
        look: lookAs(level),
        meta: [],
        facts: [
          ['Target', RULES],
          ['Read', 'at each ask it has judged, and passed to the approvers it calls'],
          ['Not read', 'by an answer by rule alone'],
          ['Binds', 'once on; a proposed one only after your yes'],
        ],
      }
    case 'recheck': {
      const { answer, answered, right, widened, why, filed } = e.row
      const [word, tone] = recheckedOf(d, e.row)
      const moment = right && !widened ? 'verdict' : 'rework'
      return {
        text: [word, why].filter(Boolean).join(' · '),
        look: lookAs(level, answered ? moment : undefined),
        meta: [answered && <Age key="at" epoch={answered} />],
        facts: [
          ['Answer', answer],
          [
            'Recheck',
            <ToneText key="recheck" tone={tone}>
              {word}
            </ToneText>,
          ],
          ...(filed ? [['Filed', '#' + filed] satisfies [string, ReactNode]] : []),
        ],
      }
    }
    case 'decision': {
      const ending = dialogueOf(d, e.row.ask)?.outcome
      const moment = momentOf(ending === 'reworked' || ending === 'landed' ? ending : e.row.outcome)
      return {
        text: [decisionText(e.row), e.row.why].filter(Boolean).join(' · '),
        look: lookAs(level, isJudging(e.row) ? 'judging' : moment),
        meta: [decisionBy(e.row, DEPUTY), <Age key="at" epoch={e.row.at} />],
        facts: factsOf(e.row),
      }
    }
  }
}

function summaryHead(s: Summary) {
  if (s.writing) return 'being written'
  if (s.read) return periodText(s) + ' · read'
  return sinceText(s).replace(/^S/, 's')
}

// The record's border names the issue, or the level, rules or summary itself.
export function recordHead(e: DeputyEntry, item: DeskItem): DeskItem {
  if (e.in === 'summary') return { ...item, ref: 'Summary', title: summaryHead(e.row) }
  if (e.in === 'level') return { ...item, ref: 'Level', title: levelMark(e.row.level) }
  if (e.in === 'rules') return { ...item, ref: '', title: 'Rules' }
  return { ...item, title: e.row.title }
}

type RecordProps<E> = { d: DeputyBoard; e: E; acts: MenuItem[]; onIssue: (id: number) => void }

// The picked row of the desk's view: a summary as its report, any other as ToldRecord.
export function DeputyRecord({ e, ...rest }: RecordProps<DeputyEntry>) {
  if (e.in !== 'summary') return <ToldRecord e={e} {...rest} />
  return (
    <div data-desk-body className="m-1 min-h-0 flex-1 overflow-y-auto px-2 pt-1 pb-2">
      {e.row.writing ? (
        <WritingNote />
      ) : (
        <SummaryReport s={e.row} meta={[agentName(DEPUTY), stateWord(rest.d)]} desk onIssue={rest.onIssue} />
      )}
    </div>
  )
}

// The critter in the row's outfit, one sentence, then its facts and controls.
function ToldRecord({ d, e, acts }: RecordProps<Told>) {
  const { text, look, meta, facts } = headOf(d, e)
  const now = d.level && (e.in === 'level' || e.in === 'rules') ? 'now ' : ''
  return (
    <div data-desk-body className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-3 pb-3">
      {/* the hat rises above the portrait's frame, which the scroller would clip */}
      <div className="flex flex-none items-center gap-4 border-b border-line pt-2.5 pb-3">
        <Portrait look={look} size={72} />
        <div className="min-w-0">
          <p className="font-semibold break-words">{text}</p>
          <Meta items={[agentName(DEPUTY), now + stateWord(d), ...meta]} />
        </div>
      </div>
      {facts.length > 0 && <Facts rows={facts} />}
      <div className="flex flex-wrap gap-2 empty:hidden">
        {acts.map(a => (
          <ActButton key={a.label} act={a} />
        ))}
      </div>
    </div>
  )
}

function ActButton({ act: { cmd, args, icon, label, confirm, tone, safe, onSelect } }: { act: MenuItem }) {
  const [armed, setArmed] = useState(false)
  if (!cmd) return <Cmd cmd="" onPress={onSelect} local icon={icon} label={label} tone={tone} outline={!!tone} />
  return (
    <ServerCmd
      cmd={cmd}
      args={args}
      icon={icon}
      label={armed ? confirm : label}
      confirm={confirm}
      onArm={setArmed}
      tone={tone}
      safe={safe}
    />
  )
}

const SEGMENT = '!h-11 min-w-0 flex-1 justify-center !rounded-none !border-0 !shadow-none'

// The user's switch of the level: more answers without the user take a second press.
function LevelSwitch({ d }: { d: DeputyBoard }) {
  const [armed, setArmed] = useState('')
  const shown = d.levels.find(l => l.level === armed) ?? d.levels.find(l => isOn(d, l.level))
  const cost = shown ? levelCost(shown) : ''
  const rules = liveRules(useBoardKey(b => b.instructions) ?? [])
  return (
    <div className="flex flex-col gap-1.5 px-3 py-2.5">
      <div className="flex gap-2">
        <div
          role="group"
          aria-label="Deputy level"
          className="flex min-w-0 flex-1 divide-x divide-line overflow-hidden rounded-lg border border-line"
        >
          {d.levels.map(l => {
            const level = oneOf(LEVELS, l.level)
            if (!level) return null
            const numeral = level !== OFF && 'font-serif tracking-wider'
            if (isOn(d, level))
              return (
                <span
                  key={level}
                  aria-current="true"
                  aria-label={levelWord(level) + ', on now'}
                  className={clsx(
                    'flex h-11 min-w-0 flex-1 items-center justify-center bg-accent/15 text-body font-semibold text-accent',
                    numeral,
                  )}
                >
                  {levelMark(level)}
                </span>
              )
            return (
              <Cmd
                key={level}
                cmd="deputy"
                args={{ level }}
                label={levelMark(level)}
                ariaLabel={levelWord(level)}
                confirm={raises(d, level) ? `Turn on level ${levelMark(level)}?` : undefined}
                safe
                onArm={on => {
                  if (on) setArmed(level)
                  else setArmed(was => (was === level ? '' : was))
                }}
                className={clsx(SEGMENT, numeral)}
              />
            )
          })}
        </div>
        <div id={partId('rules')} className="flex flex-none">
          <a
            href={rulesHref()}
            onClick={pickRules}
            className="flex h-11 items-center gap-1.5 rounded-lg border border-line px-3 text-body whitespace-nowrap text-accent hover:bg-hover/60"
          >
            Rules
            {rules > 0 && <span className="text-mute tabular-nums">{rules}</span>}
            <span aria-hidden>→</span>
          </a>
        </div>
      </div>
      <p className="text-meta break-words text-mute">
        {armed && <span className="t-you tone">Press {levelMark(armed)} again to turn it on. </span>}
        {shown
          ? [shown.does, cost].filter(Boolean).join(' · ')
          : 'No level chosen: the deputy is off and every ask is yours. Choose a level.'}
      </p>
    </div>
  )
}

// `low` puts the row's controls under `end`: the unfold button and `link`, a link of its own.
type LineProps = {
  item: number
  text: string
  why?: string
  end?: ReactNode
  foot?: ReactNode
  low?: boolean
  link?: ReactNode
}

const LINE = 'flex min-h-11 min-w-0 flex-1 flex-col justify-center py-1.5'

// Whether the two lines of the folded text cut it.
function useCut(text: string | undefined, full: boolean) {
  const ref = useRef<HTMLSpanElement>(null)
  const [cut, setCut] = useState(false)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || full) return
    const measure = () => setCut(el.scrollHeight > el.clientHeight)
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [text, full])
  return [ref, cut] as const
}

// A row of Lookout's block, a tap opening its issue; a long why folds to two lines.
function Line({ item, text, why, end, foot, low, link }: LineProps) {
  const [full, setFull] = useState(false)
  const [whyRef, cut] = useCut(why, full)
  const below = (
    <>
      {why && (
        <span ref={whyRef} className={clsx('text-meta break-words text-mute', !full && 'line-clamp-2')}>
          {why}
        </span>
      )}
      {foot}
    </>
  )
  const body = (
    <>
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="flex-none font-mono text-12 text-accent">#{item}</span>
        <span className="min-w-0 flex-1 text-body break-words">{text}</span>
        {end && <span className="max-w-[45%] flex-none text-right text-meta text-mute">{end}</span>}
      </span>
      {low ? (
        <span
          className={clsx(
            'flex min-w-0 flex-col',
            (link || cut) && 'min-h-11',
            link && (cut ? 'pr-28' : 'pr-16'),
            !link && cut && 'pr-12',
          )}
        >
          {below}
        </span>
      ) : (
        below
      )}
    </>
  )
  const unfold = cut && (
    <button
      type="button"
      aria-expanded={full}
      aria-label={full ? 'Fold the reason' : 'Show the whole reason'}
      onClick={() => setFull(!full)}
      className="flex size-11 flex-none cursor-pointer items-center justify-center text-faint hover:text-fg"
    >
      <ChevronRight
        className={clsx('size-4 transition-transform motion-reduce:transition-none', full && 'rotate-90')}
      />
    </button>
  )
  return (
    <div
      className={clsx(
        'flex min-w-0 items-center gap-1 border-t border-line pr-1 pl-3 first:border-t-0 hover:bg-hover/60',
        low && 'relative',
      )}
    >
      <a data-list-row href={href('issues', 'issue', String(item))} className={clsx(LINE, (low || !cut) && 'pr-2')}>
        {body}
      </a>
      {low ? (
        <div className="absolute right-3 bottom-1.5 flex items-center">
          {unfold}
          {link}
        </div>
      ) : (
        unfold
      )}
    </div>
  )
}

function RecheckLine({ d, x }: { d: DeputyBoard; x: Rechecked }) {
  const [word, tone] = recheckedOf(d, x)
  return (
    <Line
      item={x.item}
      text={x.title}
      why={x.why}
      end={!!x.answered && <Age epoch={x.answered} />}
      foot={
        <span className="text-meta break-words text-mute">
          {x.answer} · <ToneText tone={tone}>{word}</ToneText>
        </span>
      }
      low
      link={
        !!x.filed && (
          <a
            href={href('issues', 'issue', String(x.filed))}
            aria-label={`Filed #${x.filed}`}
            className="flex h-11 min-w-11 flex-none items-center justify-end font-mono text-12 text-accent"
          >
            →#{x.filed}
          </a>
        )
      }
    />
  )
}

function DecisionLine({ d, x }: { d: DeputyBoard; x: Decision }) {
  const ask = dialogueOf(d, x.ask)
  const by = decisionBy(x)
  const [word, tone] = ask ? outcomeOf(ask.outcome) : []
  return (
    <Line
      item={x.item}
      text={decisionText(x)}
      why={x.why}
      end={<Age epoch={x.at} />}
      foot={
        (word || by) && (
          <span className="text-meta break-words text-mute">
            {word && <ToneText tone={tone}>{word}</ToneText>}
            {word && by && ' · '}
            {by}
          </span>
        )
      }
    />
  )
}

function Lines<T>({ rows, empty, line }: { rows?: T[]; empty: string; line: (row: T) => ReactNode }) {
  const { shown, hidden, more } = useShown(rows ?? [])
  if (!rows?.length) return <Empty compact>{empty}</Empty>
  return (
    <>
      {shown.map(line)}
      <ShowMore hidden={hidden} onShow={more} />
    </>
  )
}

const partId = (name: string) => `${DEPUTY_ID}-${name}`

function Parts({ d }: { d: DeputyBoard }) {
  return (
    <div className="border-t border-line">
      <LevelSwitch d={d} />
      <div className="border-t border-line">
        <Section id={partId('levels')} title="Levels">
          <div className="px-3 py-2">
            <Facts rows={levelFacts(d)} />
          </div>
        </Section>
        <Section id={partId('summaries')} title="Summaries" count={earlierSummaries(d).length}>
          <EarlierSummaries d={d} />
        </Section>
        {d.recheck && (
          <Section id={partId('checks')} title="Recheck" count={<RecheckState r={d.recheck} />}>
            <Lines rows={d.recheck.rows} empty="No recheck yet." line={x => <RecheckLine key={x.item} d={d} x={x} />} />
            {!!d.recheck.rows?.length && (
              <p className="border-t border-line px-3 py-2 text-meta text-mute">Next: {countedText(d.recheck)}</p>
            )}
          </Section>
        )}
        <Section
          id={partId('decisions')}
          title="Decisions"
          count={d.decisions?.length ?? 0}
          fixed
          flush
          className="!border-b-0"
        >
          <Lines rows={d.decisions} empty="No decision yet." line={x => <DecisionLine key={askKey(x)} d={d} x={x} />} />
        </Section>
      </div>
    </div>
  )
}

// Lookout's block of the deputy: its head says the level and what it judges, then the unread summary; the rest unfolds.
export function Deputy() {
  const d = useBoardKey(b => b.deputy)
  const now = useNow(5000) / 1000
  const [open, setOpen] = useFold(DEPUTY_ID)
  useAnchorFlash(DEPUTY_ID)
  if (!d) return null
  return (
    <>
      <section id={DEPUTY_ID} data-block-root className="border-b border-line data-[flash]:bg-accent/10">
        <h2>
          <button
            type="button"
            data-block-head
            aria-expanded={open}
            onClick={() => setOpen(!open)}
            className="flex w-full cursor-pointer items-center gap-3 px-3 py-2 text-left hover:bg-hover/60"
          >
            <Portrait look={deputyLook(d, now)} size={44} />
            <span className="min-w-0 flex-1">
              <span className="block text-body font-semibold">
                {agentName(DEPUTY)} · {stateWord(d)}
              </span>
              <Doing d={d}>
                {kilo(d.today_tokens)} tokens today
                {!!d.summary_tokens && `, ${kilo(d.summary_tokens)} on summaries`}
              </Doing>
            </span>
            <ChevronRight className={clsx('size-4 flex-none text-faint transition-transform', open && 'rotate-90')} />
          </button>
        </h2>
        <NewSummary d={d} />
        {open && <Parts d={d} />}
      </section>
      {/* A gap ends the open block: the section heads below look like the ones inside. */}
      {open && <div aria-hidden className="h-3 border-b border-line" />}
    </>
  )
}
