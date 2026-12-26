import type { ReactNode } from 'react'

import clsx from 'clsx'
import {
  ArrowUpRight,
  ChevronRight,
  Copy,
  Ellipsis,
  Eye,
  HardDrive,
  MessageCircle,
  MousePointerClick,
  PinOff,
  Play,
  RefreshCw,
  RotateCcw,
  ScanSearch,
  Search,
  X,
} from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { Fragment, useState } from 'react'

import {
  asCall,
  ChatLaunch,
  Cmd,
  CopyText,
  Critter,
  Dot,
  featureHref,
  FLASH,
  GARAGE_ROUTE,
  garageAnchor,
  garageKinds,
  href,
  KINDS,
  kindOf,
  limitWhy,
  memberHref,
  memberOf,
  members,
  OpenLink,
  PatrolRow,
  RowAge,
  Section,
  SENIOR,
  ShowMore,
  takeOf,
  TONE,
  useAnchor,
  useRecordRow,
  Widget,
  type Act,
  type CardMode,
} from '../../sdk'

import type {
  Board,
  Cause,
  CheckRow,
  CommandCall,
  FeatureRow,
  Kind,
  MechanicRun,
  Member,
  Tone,
  Verdict,
} from '../../sdk'

const MECHANIC = 'mechanic'

type Action =
  | { kind: 'check'; name: string }
  | { kind: 'panel'; name: string; owner: string }
  | { kind: 'page'; name: string; feature: string }
  | { kind: 'refresh'; name: string }
  | { kind: 'row'; table: string; id: number }
  | { kind: 'unpin'; id: number }
  | { kind: 'ask'; key: string }

export const causeKey = (c: Cause) => c.id ?? c.kind + ':' + c.what

// The button of a cause: the known fix when the page can run it, else a chat with the mechanic.
export function garageAction(c: Cause, checks: CheckRow[], team: Member[], features: FeatureRow[]): Action {
  const { kind, name = '', id } = c.fix
  if (kind === 'check' && checks.some(k => k.name === name && k.every)) return { kind, name }
  if (kind === 'refresh' && name) return { kind, name }
  if (kind === 'row' && name && id) return { kind, table: name, id }
  if (kind === 'unpin' && id) return { kind, id }
  if (kind === 'panel') {
    const feature = features.find(f => f.pages?.includes(name))
    if (feature) return { kind: 'page', name, feature: feature.name }
    const owner = team.find(m => m.panels?.includes(name))
    if (owner) return { kind, name, owner: owner.role }
  }
  return { kind: 'ask', key: causeKey(c) }
}

function IssueLinks({ ids }: { ids: number[] }) {
  return (
    <>
      {ids.length === 1 ? 'issue ' : 'issues '}
      {ids.map((id, i) => (
        <Fragment key={id}>
          {i > 0 && ', '}
          <a href={href('issues', 'issue', String(id))} className="t-accent tone hover:underline">
            #{id}
          </a>
        </Fragment>
      ))}{' '}
      filed
    </>
  )
}

const ACTION_LABEL: Record<string, string> = { refresh: 'Refresh', dismiss: 'Dismiss', unpin: 'Unpin' }

// The word and the parts of a verdict: what the row came to, why, and what its rule's button does.
function verdictParts(c: Cause, run: MechanicRun | undefined, v: Verdict): { word: string; parts: ReactNode[] } {
  const parts: ReactNode[] = []
  if (v.kind === 'fine') {
    if (v.text && v.text !== c.mechanic?.note) parts.push(v.text)
    if (v.repeats && v.repeats > 1) parts.push('seen ' + v.repeats + '×')
    return { word: 'not a failure', parts }
  }
  if (v.kind === 'bug' || v.kind === 'broken') {
    if (v.issues?.length) parts.push(<IssueLinks key="issues" ids={v.issues} />)
    return { word: v.kind, parts }
  }
  if (v.kind === 'user') {
    if (v.text) parts.push(v.text)
    if (v.ask) parts.push('ask in Your move')
    if (v.action?.does) parts.push(ACTION_LABEL[v.action.kind] + ' ' + v.action.does)
    return { word: 'yours', parts }
  }
  const { state, take } = takeOf(c, run)
  if (state === 'running') parts.push('running', 'run #' + (take?.run || run?.id))
  else if (state === 'queued') parts.push('queued')
  else if (state === 'done' && v.text) parts.push(v.text)
  else parts.push('not sent')
  return { word: 'diagnosing', parts }
}

// The mechanic's note on a backing block: one clamped line, the whole note in place on click.
function Note({ note }: { note: string }): ReactNode {
  const [open, setOpen] = useState(false)
  return (
    <button
      type="button"
      aria-expanded={open}
      onClick={() => setOpen(o => !o)}
      className="mt-2 flex w-full cursor-pointer items-start gap-2 rounded-md bg-raised px-3 py-2 text-left"
    >
      <ChevronRight className={clsx('mt-0.5 size-3.5 shrink-0 text-faint transition-transform', open && 'rotate-90')} />
      <span
        className={clsx(
          'min-w-0 flex-1',
          open
            ? 'text-12h leading-relaxed break-words whitespace-pre-wrap text-fg'
            : 'truncate text-meta leading-snug text-mute',
        )}
      >
        {open ? note : note.split('\n')[0]}
      </span>
    </button>
  )
}

// The take seq a row's eye sends; none for a row without an eye.
function seenSeq(c: Cause, run?: MechanicRun): number | undefined {
  const kind = kindOf(c, run)
  const settled =
    kind === 'broken' || kind === 'issue' || kind === 'fine' || (kind === 'new' && takeOf(c, run).state === 'done')
  return settled ? c.mechanic?.seq : undefined
}

// The take seqs Mark all seen sends, each once.
export const seenSeqs = (rows: Cause[], run?: MechanicRun): number[] => [
  ...new Set(rows.flatMap(c => seenSeq(c, run) ?? [])),
]

function MarkAllSeen({ rows, run }: { rows: Cause[]; run?: MechanicRun }): ReactNode {
  const seqs = seenSeqs(rows, run)
  if (!seqs.length) return null
  return (
    <Cmd
      cmd="cause-seen"
      args={{ ids: seqs }}
      track={false}
      icon={<Eye className="size-3.5" />}
      tone="you"
      title="Mark all seen"
    />
  )
}

// The verdict line under a row's title: its word in the row's tone, an auto mark for a rule's, then the parts.
function VerdictLine({ c, run, kind }: { c: Cause; run?: MechanicRun; kind: Kind }) {
  const v: Verdict = c.verdict ?? { kind: 'diagnosing' }
  const { word, parts } = verdictParts(c, run, v)
  if (c.kind === 'error') parts.push('no cause on the board')
  return (
    <div className="text-meta leading-snug break-words text-mute">
      <span className={clsx('tone font-medium', 't-' + TONE[kind])}>{word}</span>
      {v.source === 'rule' && <span className="chip-t t-idle ml-1.5 rounded px-1 text-10h">auto</span>}
      {parts.map((p, i) => (
        <Fragment key={i}>
          {' · '}
          {p}
        </Fragment>
      ))}
    </div>
  )
}

const ICON = 'size-3.5'

type CauseContext = { b?: Board; checks: CheckRow[]; run?: MechanicRun; inert?: boolean }

// `bare`: the button is the icon alone.
function cmdAct(
  id: string,
  call: CommandCall,
  { icon, bare, inert, ...a }: { label: string; icon: ReactNode; title: string; bare?: boolean; inert?: boolean },
  over: { track?: boolean; tone?: Tone } = {},
): Act {
  const button = (
    <Cmd {...call} {...over} label={bare ? undefined : a.label} icon={icon} title={a.title} inert={inert} />
  )
  return { id, ...call, ...a, icon, button }
}

// What a rule offers on its row: Refresh runs the job, Unpin removes the pin, Dismiss acks the message.
function ruleAct(v?: Verdict, inert?: boolean): Act | undefined {
  const a = v?.action
  if (!a) return undefined
  const label = ACTION_LABEL[a.kind]
  const title = label + (a.does ? ': ' + a.does : '')
  if (a.kind === 'refresh') {
    const call = { cmd: 'refresh', args: { jobs: a.name.split(' ') } } as const
    return cmdAct('rule', call, { label, title, icon: <RefreshCw className={ICON} />, inert }, { track: false })
  }
  if (a.kind === 'unpin') {
    const call = { cmd: 'unpin', args: { id: Number(a.name) } } as const
    return cmdAct('rule', call, { label, title, icon: <PinOff className={ICON} />, inert }, { track: false })
  }
  const call = { cmd: 'dismiss', args: { name: a.name } } as const
  return cmdAct('rule', call, { label, title, icon: <X className={ICON} />, bare: true, inert })
}

const askWhy = (b?: Board) => limitWhy(b ?? null, b?.areas?.find(a => a.area.agent === MECHANIC)?.profile)
const askLabel = () => 'Ask ' + (memberOf(MECHANIC)?.nick ?? MECHANIC)

// The launch of a chat with the mechanic about the cause; `open` and `anchor` let a menu row open it.
export function AskButton({
  c,
  inert,
  b,
  labelled,
  cap,
  ...held
}: {
  c: Cause
  inert?: boolean
  b?: Board
  labelled?: boolean
  cap?: ReactNode
  open?: boolean
  onOpenChange?: (open: boolean) => void
  anchor?: boolean
}) {
  const why = askWhy(b)
  return (
    <ChatLaunch
      cmd="agent-chat"
      args={{
        name: MECHANIC,
        text: causeKey(c)
          .replace(/\p{Cc}+/gu, ' ')
          .trim(),
      }}
      label={askLabel()}
      iconOnly={!labelled}
      icon={<MessageCircle className="size-3.5" />}
      cap={cap}
      launch={memberOf(MECHANIC)?.chat}
      files={['cause ' + causeKey(c)]}
      title={why ?? 'Open a chat with the mechanic'}
      inert={inert || !!why}
      {...held}
    />
  )
}

export const checkAct = (name: string, inert?: boolean): Act =>
  cmdAct(
    'fix',
    { cmd: 'check-run', args: { name } },
    { label: 'Run check', title: 'Run ' + name + ' now', icon: <Play className={ICON} />, inert },
    { track: false },
  )

// What the page can do about the cause itself.
function fixActs(a: Action, inert?: boolean): Act[] {
  const own = { track: false }
  if (a.kind === 'check') return [checkAct(a.name, inert)]
  if (a.kind === 'refresh')
    return [
      cmdAct(
        'fix',
        { cmd: 'refresh', args: { jobs: [a.name] } },
        { label: 'Refresh', title: 'Run ' + a.name + ' now', icon: <RefreshCw className={ICON} />, inert },
        own,
      ),
    ]
  if (a.kind === 'row') {
    const retry = asCall(a.table + '-retry', { id: a.id })
    const cancel = asCall(a.table + '-cancel', { id: a.id })
    const again =
      a.table === 'subscription' ? 'Reopen subscription ' + a.id : 'Queue ' + a.table + ' ' + a.id + ' again'
    const end = 'End ' + a.table + ' ' + a.id + ' for good'
    return [
      ...(retry
        ? [cmdAct('fix', retry, { label: 'Retry', title: again, icon: <RotateCcw className={ICON} />, inert }, own)]
        : []),
      ...(cancel
        ? [cmdAct('end', cancel, { label: 'Cancel', title: end, icon: <X className={ICON} />, inert }, own)]
        : []),
    ]
  }
  if (a.kind !== 'page' && a.kind !== 'panel') return []
  const to = (a.kind === 'page' ? featureHref(a.feature) + '#page-' : memberHref(a.owner) + '#panel-') + a.name
  const label = 'Open ' + a.name
  return [
    {
      id: 'fix',
      label,
      icon: <HardDrive className={ICON} />,
      href: to,
      button: (
        <a
          href={to}
          className="inline-flex h-7 items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-12 font-medium whitespace-nowrap select-none hover:bg-hover"
        >
          <HardDrive className="size-3.5" />
          {label}
        </a>
      ),
    },
  ]
}

const actionOf = (c: Cause, { b, checks }: CauseContext) => garageAction(c, checks, members(), b?.features ?? [])

const ruleRefreshes = (c: Cause, a: Action) => {
  const rule = c.verdict?.action
  return rule?.kind === 'refresh' && a.kind === 'refresh' && rule.name === a.name
}

const copyOf = (c: Cause) => [c.feature, c.what, c.why].filter(Boolean).join(': ')

// Every action of a cause, first what clears it. Ask opens the launch the caller holds with `onAsk`; a limit turns it off.
export function causeActs(c: Cause, ctx: CauseContext, onAsk?: () => void): Act[] {
  const { b, run, inert } = ctx
  const kind = kindOf(c, run)
  const action = actionOf(c, ctx)
  const running = kind === 'running'
  const rule = running ? undefined : ruleAct(c.verdict, inert)
  const seq = seenSeq(c, run)
  const link = itemLink(c)
  const acts: (Act | false | undefined)[] = [
    ...(running || ruleRefreshes(c, action) ? [] : fixActs(action, inert)),
    rule,
    seq !== undefined &&
      cmdAct(
        'seen',
        { cmd: 'cause-seen', args: { ids: [seq] } },
        { label: 'Mark seen', title: 'Mark seen', icon: <Eye className={ICON} />, bare: true, inert },
        { track: false, tone: 'you' },
      ),
    !!c.id &&
      !c.verdict?.action &&
      (kind !== 'fine' || !c.mechanic) &&
      cmdAct(
        'dismiss',
        { cmd: 'dismiss', args: { name: c.id } },
        { label: 'Dismiss', title: 'Dismiss', icon: <X className={ICON} />, bare: true, inert },
      ),
    action.kind !== 'unpin' && {
      id: 'ask',
      label: askLabel(),
      icon: <MessageCircle className={ICON} />,
      disabled: askWhy(b),
      sends: true,
      opens: true,
      onSelect: onAsk,
      button: <AskButton c={c} inert={inert} b={b} />,
    },
    !!c.feature && {
      id: 'feature',
      label: 'Open feature ' + c.feature,
      icon: <ArrowUpRight className={ICON} />,
      href: featureHref(c.feature),
      button: <FeatureLink name={c.feature} />,
    },
    link && { id: 'item', label: 'Open ' + link.label, icon: <ArrowUpRight className={ICON} />, href: link.to },
    ...(c.verdict?.issues ?? []).map(n => ({
      id: 'issue-' + n,
      label: 'Open issue #' + n,
      icon: <ArrowUpRight className={ICON} />,
      href: href('issues', 'issue', String(n)),
    })),
    {
      id: 'copy',
      label: 'Copy the text',
      icon: <Copy className={ICON} />,
      copy: copyOf(c),
      button: <CopyText text={copyOf(c)} />,
    },
  ]
  return acts.filter((a): a is Act => !!a)
}

// A cause as one line: its title, the verdict's word with its issues, its tone, and whether it waits for the user.
export function causeLine(c: Cause, run?: MechanicRun) {
  const v = c.verdict ?? { kind: 'diagnosing' }
  const kind = kindOf(c, run)
  const word = verdictParts(c, run, v).word
  const issues = (v.issues ?? []).map(n => '#' + n)
  return { state: [word, ...issues].join(' · '), tone: TONE[kind], yours: kind === 'fix' }
}

function Followers({ c }: { c: Cause }) {
  const items = c.items ?? []
  if (!items.length) return null
  return (
    <details className="mt-1 text-12 text-faint">
      <summary className="cursor-pointer">{items.length} follow from it</summary>
      {items.map(i => (
        <div key={i.kind + ':' + i.name} className="pl-3 break-words">
          <span className="font-mono">
            {i.kind} {i.name}
          </span>
          {i.why && <span> · {i.why}</span>}
        </div>
      ))}
    </details>
  )
}

// The row whose Ask launch is open, by its cause's key; `byAct`: the row's action opened it, not its button.
type AskHeld = { open?: string; set: (key: string, open: boolean, byAct?: boolean) => void }

type GarageRowProps = {
  c: Cause
  checks: CheckRow[]
  b?: Board
  run?: MechanicRun
  inert?: boolean
  onFocus?: (key: string) => void
  ask?: AskHeld
}

function GarageRow({ c, checks, b, run, inert, onFocus, ask }: GarageRowProps) {
  const key = causeKey(c)
  const kind = kindOf(c, run)
  const tone = TONE[kind]
  const ctx = { b, checks, run, inert }
  const action = actionOf(c, ctx)
  const acts = causeActs(c, ctx, ask && (() => ask.set(key, true, true)))
  // A record row on a desk alone.
  const mark = useRecordRow({ acts })
  const button = (...ids: string[]) =>
    ids.map(id => <Fragment key={id}>{acts.find(a => a.id === id)?.button}</Fragment>)
  const take = takeOf(c, run)
  const hasFix = kind === 'running' || (action.kind !== 'ask' && !ruleRefreshes(c, action)) || !!c.verdict?.action
  const common = (
    <div data-block="common" data-row-acts className="flex shrink-0 items-center gap-2">
      {button('feature')}
      {ask && acts.some(a => a.id === 'ask') ? (
        <AskButton c={c} inert={inert} b={b} open={ask.open === key} onOpenChange={on => ask.set(key, on)} />
      ) : (
        button('ask')
      )}
    </div>
  )
  const note = noteOf(c, run)
  const hasTail = (c.items?.length ?? 0) > 0 || !!note
  return (
    <motion.div
      {...mark}
      id={garageAnchor(c)}
      className={'ref' in mark ? clsx('ring-inset', FLASH) : undefined}
      onFocus={() => onFocus?.(key)}
      exit={{ opacity: 0, height: 0 }}
    >
      <PatrolRow
        lead={<Dot tone={tone} pulse={kind === 'running'} />}
        title={c.feature ? c.feature + ': ' + c.what : c.what}
        titleClass="break-words"
        right={
          <>
            <RowAge ts={c.since} className="text-meta text-faint" />
            <span data-row-acts className="contents">
              {button('copy', 'dismiss', 'seen')}
            </span>
            {!hasFix && common}
          </>
        }
        below={
          hasFix || hasTail ? (
            <>
              {hasFix && (
                <div className="mt-1.5 flex min-h-7 items-center justify-between gap-2">
                  <div data-block="fix" data-row-acts className="flex min-w-0 items-center gap-2">
                    {kind === 'running' ? (
                      <MechanicScene since={run?.started || take.take?.at} />
                    ) : (
                      button('fix', 'end', 'rule')
                    )}
                  </div>
                  {common}
                </div>
              )}
              <Followers c={c} />
              {note && <Note note={note} />}
            </>
          ) : undefined
        }
      >
        <CauseText c={c} run={run} />
      </PatrolRow>
    </motion.div>
  )
}

const noteOf = (c: Cause, run?: MechanicRun) => {
  const { state, take } = takeOf(c, run)
  return state === 'done' && take?.note && kindOf(c, run) !== 'issue' ? take.note : ''
}

function CauseText({ c, run }: { c: Cause; run?: MechanicRun }) {
  return (
    <>
      {c.why && <div className="text-meta leading-snug break-words text-mute">{c.why}</div>}
      {c.fix.how && <div className="text-12 text-mute">{c.fix.how}</div>}
      <ItemLink c={c} />
      <VerdictLine c={c} run={run} kind={kindOf(c, run)} />
    </>
  )
}

// A cause without its buttons: why, how to clear it, the verdict, what follows from it and the mechanic's note.
export function CauseBody({ c, run }: { c: Cause; run?: MechanicRun }) {
  const note = noteOf(c, run)
  return (
    <div id={garageAnchor(c)} className={clsx('rounded-lg', FLASH)}>
      {kindOf(c, run) === 'running' && (
        <div className="pb-1.5">
          <MechanicScene since={run?.started || takeOf(c, run).take?.at} />
        </div>
      )}
      <CauseText c={c} run={run} />
      <Followers c={c} />
      {note && <Note note={note} />}
    </div>
  )
}

// The link to what the error concerns: its item, else its task.
function itemLink(c: Cause): { to: string; label: string } | undefined {
  const { item, item_kind: kind, task } = c
  if (item) {
    if (kind === 'review') return { to: href('reviews', String(item)), label: kind + ' #' + item }
    if (kind === 'part' && task) return { to: href('task', task, 'part', String(item)), label: 'part #' + item }
    if (kind === 'issue') return { to: href('issues', 'issue', String(item)), label: 'issue #' + item }
  }
  if (task) return { to: href('task', task), label: 'task ' + task }
  return undefined
}

function ItemLink({ c }: { c: Cause }) {
  const link = itemLink(c)
  if (!link) return null
  return (
    <div className="text-meta leading-snug text-mute">
      <a href={link.to} className="t-accent tone hover:underline">
        {link.label}
      </a>
    </div>
  )
}

// The compact link to the feature whose code raised the row.
function FeatureLink({ name }: { name: string }) {
  return (
    <a
      href={featureHref(name)}
      title={'Open feature ' + name}
      aria-label={'Open feature ' + name}
      className="inline-flex h-7 items-center rounded-lg border border-line bg-panel px-1.5 text-fg select-none hover:bg-hover"
    >
      <ArrowUpRight className="size-3.5" />
    </a>
  )
}

const PHASES = [
  { label: 'studying', icon: Search },
  { label: 'thinking', icon: Ellipsis },
  { label: 'looking for a button', icon: MousePointerClick },
]

export const INVESTIGATING: readonly string[] = [
  'digging in',
  'poking around',
  'tracing',
  'reading logs',
  'connecting dots',
  'sniffing around',
  'squinting',
  'grepping',
  'inspecting',
  'puzzling it out',
  'rummaging',
  'following the trail',
]

const pick = (not?: string) => {
  const rest = INVESTIGATING.filter(w => w !== not)
  return rest[Math.floor(Math.random() * rest.length)]
}

// The mechanic at work on a row: its head bobs and tilts while four props take turns, then the run's age.
function MechanicScene({ since }: { since?: number }) {
  const kind = memberOf(MECHANIC)?.kind ?? 'monkey'
  const [word, setWord] = useState(() => pick())
  const phases = [...PHASES, { label: word, icon: ScanSearch }]
  return (
    <div className="mechanic-scene flex min-w-0 items-center gap-2" data-testid="mechanic-scene">
      <span className="mechanic-head inline-flex shrink-0">
        <Critter kind={kind} name={MECHANIC} mood="busy" size={28} head />
      </span>
      <span className="mechanic-props relative block h-7 w-36 min-w-0">
        {phases.map(({ label, icon: Icon }, i) => (
          <span
            key={i}
            title={label}
            onAnimationIteration={i === 3 ? () => setWord(pick(word)) : undefined}
            className={clsx(
              'mechanic-phase absolute inset-0 flex items-center gap-1.5 text-meta text-mute',
              'mechanic-phase-' + i,
            )}
          >
            <Icon className="t-work tone size-3.5 shrink-0" />
            <span className="truncate">{label}</span>
          </span>
        ))}
      </span>
      <RowAge ts={since} className="shrink-0 text-meta text-faint" />
    </div>
  )
}

// The rows, each with what, why, the mechanic's mark and its buttons; what follows from a cause folds under it. On a
// desk `onFocus` hears the row that takes the focus and `ask` holds the open Ask launch.
export function GarageList({
  causes,
  errors = [],
  ...row
}: Omit<GarageRowProps, 'c'> & { causes: Cause[]; errors?: Cause[] }): ReactNode {
  return (
    <AnimatePresence initial={false}>
      {[...causes, ...errors].map(c => (
        <GarageRow key={causeKey(c)} c={c} {...row} />
      ))}
    </AnimatePresence>
  )
}

// The header count: the most senior group and `+N` for the other rows not fine; the tip has every group.
export function garageCount(rows: Cause[], run?: MechanicRun): ReactNode {
  const n = garageKinds(rows, run)
  const shown = KINDS.filter(k => n.get(k))
  if (!shown.length) return null
  const top = SENIOR.find(k => n.get(k)) ?? 'fine'
  const more = shown.reduce((sum, k) => sum + (k === top || k === 'fine' ? 0 : (n.get(k) ?? 0)), 0)
  return (
    <span title={shown.map(k => `${n.get(k)} ${k}`).join(' · ')}>
      <span className={clsx('tone', 't-' + TONE[top])}>
        {n.get(top)} {top}
      </span>
      {more > 0 && ` · +${more}`}
    </span>
  )
}

const SECTION_ROWS = 6

export function Garage({ b }: { b: Board }) {
  const rows = [...(b.causes ?? []), ...(b.errors ?? [])]
  const [all, setAll] = useState(false)
  const anchor = useAnchor()
  if (!all && anchor && rows.findIndex(c => garageAnchor(c) === anchor) >= SECTION_ROWS) setAll(true)
  if (!rows.length) return null
  const shown = all ? rows : rows.slice(0, SECTION_ROWS)
  return (
    <Section
      id="patrol-garage"
      title="Garage"
      count={garageCount(rows, b.mechanic_run)}
      right={
        <>
          <MarkAllSeen rows={rows} run={b.mechanic_run} />
          <OpenLink to={GARAGE_ROUTE} label="Garage" expand />
        </>
      }
    >
      <GarageList causes={shown} run={b.mechanic_run} checks={b.checks ?? []} b={b} />
      <ShowMore hidden={rows.length - shown.length} onShow={() => setAll(true)} />
    </Section>
  )
}

export function GarageWidget({ b, mode = 'compact', collapse }: { b: Board; mode?: CardMode; collapse?: string[] }) {
  const causes = b.causes ?? []
  const errors = b.errors ?? []
  const empty = !causes.length && !errors.length
  return (
    <Widget
      id="patrol-garage"
      title="Garage"
      mode={mode}
      open={GARAGE_ROUTE}
      expand
      collapse={collapse}
      tall
      count={causes.length + errors.length || undefined}
      right={<MarkAllSeen rows={[...causes, ...errors]} run={b.mechanic_run} />}
    >
      <div className="min-h-0 flex-1 overflow-y-auto">
        <GarageList causes={causes} errors={errors} run={b.mechanic_run} checks={b.checks ?? []} b={b} />
        {empty && <p className="px-3 py-4 text-12h text-faint">Garage is empty.</p>}
      </div>
    </Widget>
  )
}
