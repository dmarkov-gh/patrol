import type { ReactNode } from 'react'

import clsx from 'clsx'
import {
  ArrowUpRight,
  ChevronRight,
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
  Wrench,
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
  NavRow,
  OpenLink,
  PatrolRow,
  RowAge,
  Section,
  takeOf,
  TONE,
  Widget,
  type CardMode,
} from '../../sdk'

import type { Board, Cause, CheckRow, FeatureRow, Kind, MechanicRun, Member, Verdict } from '../../sdk'

const MECHANIC = 'mechanic'

type Action =
  | { kind: 'check'; name: string }
  | { kind: 'panel'; name: string; owner: string }
  | { kind: 'page'; name: string; feature: string }
  | { kind: 'refresh'; name: string }
  | { kind: 'row'; table: string; id: number }
  | { kind: 'unpin'; id: number }
  | { kind: 'ask'; key: string }

const keyOf = (c: Cause) => c.id ?? c.kind + ':' + c.what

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
  return { kind: 'ask', key: keyOf(c) }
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
            ? 'text-[12.5px] leading-relaxed break-words whitespace-pre-wrap text-fg'
            : 'truncate text-[11.5px] leading-snug text-mute',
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

function MarkAllSeen({ rows, run }: { rows: Cause[]; run?: MechanicRun }): ReactNode {
  const seqs = [...new Set(rows.flatMap(c => seenSeq(c, run) ?? []))]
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
    <div className="text-[11.5px] leading-snug break-words text-mute">
      <span className={clsx('tone font-medium', 't-' + TONE[kind])}>{word}</span>
      {v.source === 'rule' && <span className="chip-t t-idle ml-1.5 rounded px-1 text-[10.5px]">auto</span>}
      {parts.map((p, i) => (
        <Fragment key={i}>
          {' · '}
          {p}
        </Fragment>
      ))}
    </div>
  )
}

// The button a rule offers on its row: Refresh runs the job, Unpin removes the pin, Dismiss acks the message.
function RuleButton({ v, inert }: { v?: Verdict; inert?: boolean }) {
  const a = v?.action
  if (!a) return null
  const title = ACTION_LABEL[a.kind] + (a.does ? ': ' + a.does : '')
  if (a.kind === 'refresh')
    return (
      <Cmd
        cmd="refresh"
        args={{ jobs: a.name.split(' ') }}
        track={false}
        label="Refresh"
        icon={<RefreshCw className="size-3.5" />}
        title={title}
        inert={inert}
      />
    )
  if (a.kind === 'unpin')
    return (
      <Cmd
        cmd="unpin"
        args={{ id: Number(a.name) }}
        track={false}
        label="Unpin"
        icon={<PinOff className="size-3.5" />}
        title={title}
        inert={inert}
      />
    )
  return <Cmd cmd="dismiss" args={{ name: a.name }} icon={<X className="size-3.5" />} title={title} inert={inert} />
}

function AskButton({ c, inert, b }: { c: Cause; inert?: boolean; b?: Board }) {
  const why = limitWhy(b ?? null, b?.areas?.find(a => a.area.agent === MECHANIC)?.profile)
  const nick = memberOf(MECHANIC)?.nick ?? MECHANIC
  return (
    <ChatLaunch
      cmd="agent-chat"
      args={{
        name: MECHANIC,
        text: keyOf(c)
          .replace(/\p{Cc}+/gu, ' ')
          .trim(),
      }}
      label={'Ask ' + nick}
      iconOnly
      icon={<MessageCircle className="size-3.5" />}
      launch={memberOf(MECHANIC)?.chat}
      files={['cause ' + keyOf(c)]}
      title={why ?? 'Open a chat with the mechanic'}
      inert={inert || !!why}
    />
  )
}

function FixButton({ a, inert, skip }: { a: Action; inert?: boolean; skip?: boolean }) {
  if (skip) return null
  if (a.kind === 'check')
    return (
      <Cmd
        cmd="check-run"
        args={{ name: a.name }}
        track={false}
        label="Run check"
        icon={<Play className="size-3.5" />}
        title={'Run ' + a.name + ' now'}
        inert={inert}
      />
    )
  if (a.kind === 'refresh')
    return (
      <Cmd
        cmd="refresh"
        args={{ jobs: [a.name] }}
        track={false}
        label="Refresh"
        icon={<RefreshCw className="size-3.5" />}
        title={'Run ' + a.name + ' now'}
        inert={inert}
      />
    )
  if (a.kind === 'row') {
    const retry = asCall(a.table + '-retry', { id: a.id })
    const cancel = asCall(a.table + '-cancel', { id: a.id })
    return (
      <>
        {retry && (
          <Cmd
            {...retry}
            track={false}
            label="Retry"
            icon={<RotateCcw className="size-3.5" />}
            title={
              a.table === 'subscription' ? 'Reopen subscription ' + a.id : 'Queue ' + a.table + ' ' + a.id + ' again'
            }
            inert={inert}
          />
        )}
        {cancel && (
          <Cmd
            {...cancel}
            track={false}
            label="Cancel"
            icon={<X className="size-3.5" />}
            title={'End ' + a.table + ' ' + a.id + ' for good'}
            inert={inert}
          />
        )}
      </>
    )
  }
  if (a.kind === 'page' || a.kind === 'panel')
    return (
      <a
        href={(a.kind === 'page' ? featureHref(a.feature) + '#page-' : memberHref(a.owner) + '#panel-') + a.name}
        className="inline-flex h-7 items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-[12px] font-medium whitespace-nowrap select-none hover:bg-hover"
      >
        <HardDrive className="size-3.5" />
        Open {a.name}
      </a>
    )
  return null
}

function Followers({ c }: { c: Cause }) {
  const items = c.items ?? []
  if (!items.length) return null
  return (
    <details className="mt-1 text-[12px] text-faint">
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

function GarageRow({
  c,
  checks,
  b,
  run,
  inert,
}: {
  c: Cause
  checks: CheckRow[]
  b?: Board
  run?: MechanicRun
  inert?: boolean
}) {
  const kind = kindOf(c, run)
  const tone = TONE[kind]
  const action = garageAction(c, checks, members(), b?.features ?? [])
  const take = takeOf(c, run)
  const rule = c.verdict?.action
  const ruleRefreshes = rule?.kind === 'refresh' && action.kind === 'refresh' && rule.name === action.name
  const hasFix = kind === 'running' || (action.kind !== 'ask' && !ruleRefreshes) || !!rule
  const common = (
    <div data-block="common" className="flex shrink-0 items-center gap-2">
      {c.feature && <FeatureLink name={c.feature} />}
      {action.kind !== 'unpin' && <AskButton c={c} inert={inert} b={b} />}
    </div>
  )
  const note = take.state === 'done' && take.take?.note && kind !== 'issue' ? take.take.note : ''
  const seq = seenSeq(c, run)
  const hasTail = (c.items?.length ?? 0) > 0 || !!note
  return (
    <PatrolRow
      lead={<Dot tone={tone} pulse={kind === 'running'} />}
      title={c.feature ? c.feature + ': ' + c.what : c.what}
      titleClass="break-words"
      right={
        <>
          <RowAge ts={c.since} className="text-[11.5px] text-faint" />
          <CopyText text={[c.feature, c.what, c.why].filter(Boolean).join(': ')} />
          {c.id && !c.verdict?.action && (kind !== 'fine' || !c.mechanic) && (
            <Cmd cmd="dismiss" args={{ name: c.id }} icon={<X className="size-3.5" />} title="Dismiss" inert={inert} />
          )}
          {seq !== undefined && (
            <Cmd
              cmd="cause-seen"
              args={{ ids: [seq] }}
              track={false}
              icon={<Eye className="size-3.5" />}
              tone="you"
              title="Mark seen"
              inert={inert}
            />
          )}
          {!hasFix && common}
        </>
      }
      below={
        hasFix || hasTail ? (
          <>
            {hasFix && (
              <div className="mt-1.5 flex min-h-7 items-center justify-between gap-2">
                <div data-block="fix" className="flex min-w-0 items-center gap-2">
                  {kind === 'running' ? (
                    <MechanicScene since={run?.started || take.take?.at} />
                  ) : (
                    <>
                      <FixButton a={action} inert={inert} skip={ruleRefreshes} />
                      <RuleButton v={c.verdict} inert={inert} />
                    </>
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
      {c.why && <div className="text-[11.5px] leading-snug break-words text-mute">{c.why}</div>}
      {c.fix.how && <div className="text-[12px] text-mute">{c.fix.how}</div>}
      <ItemLink c={c} />
      <VerdictLine c={c} run={run} kind={kind} />
    </PatrolRow>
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
    <div className="text-[11.5px] leading-snug text-mute">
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
              'mechanic-phase absolute inset-0 flex items-center gap-1.5 text-[11.5px] text-mute',
              'mechanic-phase-' + i,
            )}
          >
            <Icon className="t-work tone size-3.5 shrink-0" />
            <span className="truncate">{label}</span>
          </span>
        ))}
      </span>
      <RowAge ts={since} className="shrink-0 text-[11.5px] text-faint" />
    </div>
  )
}

// The rows, each with what, why, the mechanic's mark and its buttons; what follows from a cause folds under it.
export function GarageList({
  causes,
  errors = [],
  run,
  checks,
  b,
  inert,
}: {
  causes: Cause[]
  errors?: Cause[]
  run?: MechanicRun
  checks: CheckRow[]
  b?: Board
  inert?: boolean
}): ReactNode {
  return (
    <AnimatePresence initial={false}>
      {[...causes, ...errors].map(c => (
        <motion.div key={keyOf(c)} id={garageAnchor(c)} exit={{ opacity: 0, height: 0 }}>
          <GarageRow c={c} checks={checks} b={b} run={run} inert={inert} />
        </motion.div>
      ))}
    </AnimatePresence>
  )
}

// The header count by group, each in its tone; an empty group is left out.
export function garageCount(rows: Cause[], run?: MechanicRun): ReactNode {
  const n = garageKinds(rows, run)
  const shown = KINDS.filter(k => n.get(k))
  if (!shown.length) return null
  return (
    <>
      {shown.map((k, i) => (
        <Fragment key={k}>
          {i > 0 && ' · '}
          <span className={clsx('tone', 't-' + TONE[k])}>
            {n.get(k)} {k}
          </span>
        </Fragment>
      ))}
    </>
  )
}

export function Garage({ b }: { b: Board }) {
  const causes = b.causes ?? []
  const errors = b.errors ?? []
  if (!causes.length && !errors.length) return null
  return (
    <Section
      id="patrol-garage"
      title="Garage"
      count={garageCount([...causes, ...errors], b.mechanic_run)}
      right={
        <>
          <MarkAllSeen rows={[...causes, ...errors]} run={b.mechanic_run} />
          <OpenLink to={GARAGE_ROUTE} label="Garage" expand />
        </>
      }
    >
      <GarageList causes={causes} errors={errors} run={b.mechanic_run} checks={b.checks ?? []} b={b} />
    </Section>
  )
}

// The paired panel's row of Garage: the counts by group, the block itself opens in the wide tab.
export function GarageNav({ b }: { b: Board }): ReactNode {
  const rows = [...(b.causes ?? []), ...(b.errors ?? [])]
  const note = garageCount(rows, b.mechanic_run) ?? 'empty'
  return <NavRow to={GARAGE_ROUTE} icon={Wrench} label="Garage" note={note} block />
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
        {empty && <p className="px-3 py-4 text-[12.5px] text-faint">Garage is empty.</p>}
      </div>
    </Widget>
  )
}
