import clsx from 'clsx'
import { ArrowRight, ChevronRight, Power, Trash2, X } from 'lucide-react'
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'

import {
  Age,
  agentName,
  area,
  Cmd,
  Critter,
  Empty,
  href,
  kilo,
  Meta,
  oneOf,
  run,
  Section,
  ServerCmd,
  ShowMore,
  ToneText,
  useAnchorFlash,
  useBoardKey,
  useFold,
  useNow,
  usePanel,
  useShown,
} from '../../sdk'

import type { Board, CommandCall, DeskItem, MenuItem, Pose, Tone } from '../../sdk'

export const DEPUTY = 'deputy'
// The anchor of the deputy: Lookout's block and the desk's view.
export const DEPUTY_ID = 'steward-deputy'

export type DeputyBoard = NonNullable<Board['deputy']>
type Row<K extends 'left' | 'decisions' | 'standing'> = NonNullable<DeputyBoard[K]>[number]
type Level = DeputyBoard['levels'][number]
type Dialogue = NonNullable<DeputyBoard['history']>[number]
type Decision = Row<'decisions'>

// A row of the deputy by the group it stands in.
export type DeputyEntry =
  | { in: 'left'; key: string; row: Row<'left'> }
  | { in: 'level'; key: string; row: Level }
  | { in: 'standing'; key: string; row: Row<'standing'> }
  | { in: 'decision'; key: string; row: Decision }

const askKey = (r: { id?: number; ask?: number }) => (r.ask ? String(r.ask) : `record-${r.id}`)

export const deputyEntries = (d: DeputyBoard): DeputyEntry[] => [
  ...(d.left ?? []).map((row): DeputyEntry => ({ in: 'left', key: 'left:' + askKey(row), row })),
  ...d.levels.map((row): DeputyEntry => ({ in: 'level', key: 'level:' + row.level, row })),
  ...(d.standing ?? []).map((row): DeputyEntry => ({ in: 'standing', key: 'standing:' + row.id, row })),
  ...(d.decisions ?? []).map((row): DeputyEntry => ({ in: 'decision', key: 'decision:' + askKey(row), row })),
]

export const dialogueOf = (d: DeputyBoard, ask?: number) => (ask ? d.history?.find(h => h.ask === ask) : undefined)

const LEVELS = ['off', '1', '2', '3'] as const
const OFF = 'off'

const isOn = (d: DeputyBoard, level: string) => !d.trial && d.level === level
const rankOf = (level: string) => Number(level) || 0

// More answers without the user than now: it asks for a second press.
const raises = (d: DeputyBoard, level: string) => rankOf(level) > rankOf(d.level)

const levelWord = (level: string) => (level === OFF ? OFF : 'level ' + level)
const stateWord = (d: DeputyBoard) => (d.trial ? 'trial' : levelWord(d.level))

// A level past the first adds to those below it.
export const levelDoes = (l: Level) => (rankOf(l.level) > 1 ? '+ ' : '') + l.does

const levelCost = (l: Level) => {
  if (l.level === OFF) return ''
  return l.measured ? `≈${kilo(l.tokens ?? 0)} tokens a day` : 'tokens not measured yet'
}

// The cost in a narrow cell.
export const levelCostShort = (l: Level) => {
  if (l.level === OFF) return ''
  return l.measured ? `≈${kilo(l.tokens ?? 0)}/day` : 'not measured'
}

const waiting = (d: DeputyBoard) => d.left?.length ?? 0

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

// Who a decision stands on, with its tokens.
export function decisionBy(x: Decision): string {
  const by = x.by?.join(', ') || (x.act !== 'idle' && isRuled(x.outcome) ? BY_RULE : '')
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

function verdictText(v: NonNullable<Dialogue['verdicts']>[number], outcome: string): string {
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

const FRESH = 60 // seconds a new answer shows on the critter

type Look = { name: string; mood: Pose; tone?: Tone }

const ASLEEP: Look = { name: OFF, mood: 'idle', tone: 'idle' }

// The critter's name carries its level, then the moment it plays (`DeputyProp`).
const lookAs = (level: string, moment?: 'judging' | 'verdict' | 'rework'): Look => {
  if (moment === 'verdict') return { name: level + ' verdict', mood: 'waits', tone: 'done' }
  if (moment) return { name: `${level} ${moment}`, mood: 'busy', tone: 'work' }
  return level === OFF ? ASLEEP : { name: level, mood: 'waits' }
}

const nowName = (d: DeputyBoard) => (d.trial ? 'trial' : d.level)

export function deputyLook(d: DeputyBoard, now: number): Look {
  const level = nowName(d)
  if (level === OFF) return ASLEEP
  if (d.judging?.length) return lookAs(level, 'judging')
  const fresh = d.decisions?.find(x => x.act === 'answer' && x.outcome === 'did' && now - x.at < FRESH)
  if (fresh) return lookAs(level, dialogueOf(d, fresh.ask)?.outcome === 'reworked' ? 'rework' : 'verdict')
  return lookAs(level)
}

const Portrait = ({ look, size }: { look: Look; size: number }) => (
  <Critter kind={DEPUTY} name={look.name} mood={look.mood} tone={look.tone} size={size} />
)

const judges = (d: DeputyBoard) => [...new Set((d.judging ?? []).map(r => '#' + r.item))].join(', ')

function restText(d: DeputyBoard) {
  if (d.trial) return 'no level chosen, only records'
  return d.level === OFF ? 'asleep, every ask is yours' : ''
}

const doings = (d: DeputyBoard) =>
  [restText(d), judges(d) && 'judges ' + judges(d)].filter(Boolean).join(' · ') || 'nothing to judge'

function Doing({ d, children }: { d: DeputyBoard; children?: ReactNode }) {
  const [judging, rest] = [judges(d), restText(d)]
  return <Meta items={[rest, judging && 'judges ' + judging, !rest && !judging && 'nothing to judge', children]} />
}

// The deputy on the hero: its critter with the level in words, at 28px in the folded row. It opens the deputy.
export function DeputyTile({ d }: { d: DeputyBoard }) {
  const look = deputyLook(d, useNow(5000) / 1000)
  const name = agentName(DEPUTY)
  const tip = `${name} · ${stateWord(d)}\n\n${doings(d)}`
  return (
    <a
      href={href('issues') + '#' + DEPUTY_ID}
      title={tip}
      aria-label={tip.replace('\n\n', ' · ')}
      className="flex w-fit max-w-full min-w-0 items-center gap-3 rounded-xl bg-raised py-2 pr-4 pl-3 transition-colors group-data-row/deputy:gap-1.5 group-data-row/deputy:rounded-lg group-data-row/deputy:bg-transparent group-data-row/deputy:px-1 group-data-row/deputy:py-0 hover:bg-hover"
    >
      <span className="w-12 flex-none group-data-row/deputy:w-7 [&>svg]:h-auto [&>svg]:w-full">
        <Portrait look={look} size={48} />
      </span>
      <span className="min-w-0 group-data-row/deputy:hidden">
        <span className="block truncate text-body font-medium">
          {name} · {stateWord(d)}
        </span>
        <Doing d={d} />
      </span>
      <span className="hidden items-center gap-1 text-12 whitespace-nowrap text-mute group-data-row/deputy:flex">
        {stateWord(d).replace('level', 'lv')}
      </span>
    </a>
  )
}

type Drop = CommandCall<'deputy-standing-drop'>

const DELETE_RULE = 'Delete the rule'

const dropOf = (id: number): Drop => ({ cmd: 'deputy-standing-drop', args: { id } })

const i = 'size-3.5'

// What a row of the desk's view runs: a level turns on, the issue opens, a record of the user's is deleted.
export function deputyActs(d: DeputyBoard, e: DeputyEntry, open: (item: number) => void): MenuItem[] {
  if (e.in === 'level') {
    const level = oneOf(LEVELS, e.row.level)
    if (!level || isOn(d, level)) return []
    const label = level === OFF ? 'Turn off' : 'Turn on level ' + level
    const confirm = raises(d, level) ? label + '?' : undefined
    return [{ label, icon: <Power className={i} />, cmd: 'deputy', args: { level }, confirm }]
  }
  if (e.in === 'standing') {
    const confirm = DELETE_RULE + '?'
    return [{ label: DELETE_RULE, icon: <Trash2 className={i} />, ...dropOf(e.row.id), tone: 'fail', confirm }]
  }
  const { item } = e.row
  return [{ label: `Go to #${item}`, icon: <ArrowRight className={i} />, onSelect: () => open(item) }]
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
    ['Asked', askedOf(x).join(', ') || ['nobody', unjudged(x)].filter(Boolean).join(': ')],
    ...verdicts.flatMap((v): [string, ReactNode][] => [
      [verdicts.length > 1 ? 'Verdict ' + v.approver : 'Verdict', verdictText(v, x.outcome)],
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
    levelWord(l.level),
    [levelDoes(l), levelCost(l), isOn(d, l.level) && 'on now'].filter(Boolean).join(' · '),
  ]),
  ['Always you', 'changes of rights, approvers, CI, hooks and files outside git, and this level'],
]

const momentOf = (outcome: string) => {
  if (outcome === 'reworked') return 'rework'
  return outcome === 'landed' || outcome === 'did' ? 'verdict' : undefined
}

type Head = { text: string; look: Look; meta: ReactNode[]; facts: [string, ReactNode][] }

function headOf(d: DeputyBoard, e: DeputyEntry): Head {
  const level = nowName(d)
  const factsOf = (r: { ask?: number; step?: string; question?: string }): [string, ReactNode][] => {
    const x = dialogueOf(d, r.ask)
    if (x) return dialogueFacts(x)
    const ask = [r.step, r.question].filter(Boolean).join(' · ')
    return ask ? [['Ask', ask]] : []
  }
  switch (e.in) {
    case 'left':
      return {
        text: `Left to you: ${e.row.why}`,
        look: lookAs(level),
        meta: [<Age key="at" epoch={e.row.at} />],
        facts: factsOf(e.row),
      }
    case 'level':
      return {
        text: levelDoes(e.row),
        look: lookAs(e.row.level),
        meta: [
          levelCost(e.row),
          isOn(d, e.row.level) && 'on now',
          raises(d, e.row.level) && 'a second press turns it on',
        ],
        facts: levelFacts(d),
      }
    case 'standing':
      return {
        text: e.row.decision,
        look: lookAs(level),
        meta: ['your rule', <Age key="at" epoch={e.row.at} />],
        facts: [],
      }
    case 'decision': {
      const ending = dialogueOf(d, e.row.ask)?.outcome
      const moment = momentOf(ending === 'reworked' || ending === 'landed' ? ending : e.row.outcome)
      return {
        text: [decisionText(e.row), e.row.why].filter(Boolean).join(' · '),
        look: lookAs(level, isJudging(e.row) ? 'judging' : moment),
        meta: [decisionBy(e.row), <Age key="at" epoch={e.row.at} />],
        facts: factsOf(e.row),
      }
    }
  }
}

// The record's border names the issue, or the level or decision itself.
export function recordHead(e: DeputyEntry, item: DeskItem): DeskItem {
  if (e.in === 'level') return { ...item, ref: 'Level', title: e.row.level }
  if (e.in === 'standing') return { ...item, ref: 'Your rule', title: item.ref }
  return { ...item, title: e.row.title }
}

// The picked row of the desk's view: the critter in the row's outfit, one sentence, then its facts and controls.
export function DeputyRecord({ d, e, acts }: { d: DeputyBoard; e: DeputyEntry; acts: MenuItem[] }) {
  const { text, look, meta, facts } = headOf(d, e)
  return (
    <div data-desk-body className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-3 pb-3">
      <div className="flex flex-none items-center gap-4 border-b border-line pb-3">
        <Portrait look={look} size={72} />
        <div className="min-w-0">
          <p className="font-semibold break-words">{text}</p>
          <Meta items={[agentName(DEPUTY), (e.in === 'level' ? 'now ' : '') + stateWord(d), ...meta]} />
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

function ActButton({ act: { cmd, args, icon, label, confirm, tone, onSelect } }: { act: MenuItem }) {
  const [armed, setArmed] = useState(false)
  if (!cmd) return <Cmd cmd="" onPress={onSelect} local icon={icon} label={label} />
  return (
    <ServerCmd
      cmd={cmd}
      args={args}
      icon={icon}
      label={armed ? confirm : label}
      confirm={confirm}
      onArm={setArmed}
      tone={tone ?? (armed ? 'you' : undefined)}
    />
  )
}

// Adds a rule of the user's, a standing decision. Enter sends, Esc leaves.
export function RecordForm({ onClose }: { onClose?: () => void }) {
  const panel = usePanel()
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const line = text.replace(/\s+/g, ' ').trim()
  const reason = line ? undefined : 'No text'
  const send = async () => {
    if (reason || busy) return
    setBusy(true)
    const ok = await run('deputy-standing-add', { text: line })
    setBusy(false)
    if (!ok) return
    setText('')
    onClose?.()
  }
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      void send()
    }
    if (e.key === 'Escape' && onClose) {
      e.preventDefault()
      e.stopPropagation()
      onClose()
    }
  }
  return (
    <div role="group" aria-label="Add a rule" data-deputy-form className="flex flex-wrap items-end gap-2">
      <textarea
        aria-label="New rule"
        placeholder="New rule"
        rows={1}
        value={text}
        onChange={e => setText(e.target.value)}
        onKeyDown={onKeyDown}
        className={clsx(area, 'field-sizing-content max-h-40 min-w-40 !flex-1', panel ? 'min-h-11' : 'min-h-8 !py-1.5')}
      />
      <Cmd
        cmd=""
        onPress={() => void send()}
        label="Add"
        tone="accent"
        outline
        disabled={!!reason}
        title={reason}
        busy={busy}
        className={clsx('justify-center', panel ? '!h-11 min-w-16' : '!h-8')}
      />
    </div>
  )
}

const SEGMENT = '!h-11 min-w-0 flex-1 justify-center !rounded-none !border-0 !shadow-none'

// The user's switch of the level: more answers without the user take a second press.
function LevelSwitch({ d }: { d: DeputyBoard }) {
  const [armed, setArmed] = useState('')
  const shown = d.levels.find(l => l.level === armed) ?? d.levels.find(l => isOn(d, l.level))
  const cost = shown ? levelCost(shown) : ''
  return (
    <div className="flex flex-col gap-1.5 px-3 py-2.5">
      <div
        role="group"
        aria-label="Deputy level"
        className="flex divide-x divide-line overflow-hidden rounded-lg border border-line"
      >
        {d.levels.map(l => {
          const level = oneOf(LEVELS, l.level)
          if (!level) return null
          if (isOn(d, level))
            return (
              <span
                key={level}
                aria-current="true"
                aria-label={levelWord(level) + ', on now'}
                className="flex h-11 min-w-0 flex-1 items-center justify-center bg-accent/15 text-body font-semibold text-accent"
              >
                {level}
              </span>
            )
          return (
            <Cmd
              key={level}
              cmd="deputy"
              args={{ level }}
              label={level}
              ariaLabel={levelWord(level)}
              confirm={raises(d, level) ? `Turn on level ${level}?` : undefined}
              tone={armed === level ? 'you' : undefined}
              onArm={on => {
                if (on) setArmed(level)
                else setArmed(was => (was === level ? '' : was))
              }}
              className={SEGMENT}
            />
          )
        })}
      </div>
      <p className="text-meta break-words text-mute">
        {armed && <span className="t-you tone">Press {armed} again to turn it on. </span>}
        {shown
          ? [levelDoes(shown), cost].filter(Boolean).join(' · ')
          : 'Trial: no level chosen. It answers nothing and only records what it would do.'}
      </p>
    </div>
  )
}

function Drops({ drop, label }: { drop: Drop; label: string }) {
  const [armed, setArmed] = useState(false)
  return (
    <Cmd
      {...drop}
      icon={armed ? undefined : <X className={i} />}
      label={armed ? 'Delete?' : undefined}
      ariaLabel={label}
      title={label}
      confirm="Delete?"
      onArm={setArmed}
      className="!h-11 min-w-11 flex-none justify-center !border-transparent !bg-transparent data-armed:!bg-[var(--t)]"
    />
  )
}

type LineProps = { item?: number; text: string; why?: string; end?: ReactNode; foot?: ReactNode; drop?: ReactNode }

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
function Line({ item, text, why, end, foot, drop }: LineProps) {
  const [full, setFull] = useState(false)
  const [whyRef, cut] = useCut(why, full)
  const body = (
    <>
      <span className="flex min-w-0 items-baseline gap-2">
        {!!item && <span className="flex-none font-mono text-12 text-accent">#{item}</span>}
        <span className="min-w-0 flex-1 text-body break-words">{text}</span>
        {end && <span className="max-w-[45%] flex-none text-right text-meta text-mute">{end}</span>}
      </span>
      {why && (
        <span ref={whyRef} className={clsx('text-meta break-words text-mute', !full && 'line-clamp-2')}>
          {why}
        </span>
      )}
      {foot}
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
    <div className="flex min-w-0 items-center gap-1 border-t border-line pr-1 pl-3 first:border-t-0 hover:bg-hover/60">
      {item ? (
        <a data-list-row href={href('issues', 'issue', String(item))} className={clsx(LINE, !drop && !cut && 'pr-2')}>
          {body}
        </a>
      ) : (
        <div className={LINE}>{body}</div>
      )}
      {unfold}
      {drop}
    </div>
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

export const rulesTitle = () => `Your rules for the ${agentName(DEPUTY)}`

function Parts({ d }: { d: DeputyBoard }) {
  return (
    <div className="border-t border-line">
      <LevelSwitch d={d} />
      <div className="border-t border-line">
        <Section id={partId('left')} title="Left to you" count={waiting(d)} fixed flush>
          <Lines
            rows={d.left}
            empty="Nothing is left to you."
            line={x => <Line key={askKey(x)} item={x.item} text={x.title} why={x.why} end={<Age epoch={x.at} />} />}
          />
        </Section>
        <Section id={partId('standing')} title={rulesTitle()} count={d.standing?.length ?? 0}>
          <Lines
            rows={d.standing}
            empty="No rule of yours yet."
            line={x => <Line key={x.id} text={x.decision} drop={<Drops drop={dropOf(x.id)} label={DELETE_RULE} />} />}
          />
          <div className="border-t border-line px-3 py-2">
            <RecordForm />
          </div>
        </Section>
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

// Lookout's block of the deputy: its head says the level and what it judges; the rest unfolds.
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
              <Doing d={d}>{kilo(d.today_tokens)} tokens today</Doing>
            </span>
            <ChevronRight className={clsx('size-4 flex-none text-faint transition-transform', open && 'rotate-90')} />
          </button>
        </h2>
        {open && <Parts d={d} />}
      </section>
      {/* The gap that ends the block: Banter below has section heads like the ones inside. */}
      <div aria-hidden className="h-3 border-b border-line" />
    </>
  )
}
