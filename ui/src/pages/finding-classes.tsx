import type { ReactNode, RefObject } from 'react'

import clsx from 'clsx'
import {
  ArrowRight,
  Ban,
  Check,
  CircleDashed,
  CircleDot,
  Clock,
  Hash,
  Hourglass,
  RotateCcw,
  Send,
  type LucideIcon,
} from 'lucide-react'
import { useCallback, useRef, useState } from 'react'
import { flushSync } from 'react-dom'

import { useAnchorFlash } from '../app/hooks'
import { href, usePanel } from '../lib/route'
import { useBoard, useNow } from '../lib/store'
import { ToneText, Wrap } from '../rows/parts'
import { Age, Until } from '../ui/marks'
import { Empty, Section } from '../ui/section'
import { ShowMore, useShown } from '../ui/windowed-list'
import { ClassIssues } from '../api/tracker'

import type { ClassState, FindingClass } from '../api/tracker'
import type { Tone } from '../lib/types'

const JOB = 'finding-classes'
const CLOSED = 'st-area-classes-closed'
const UNDER = 'st-area-classes-under'
const SECTION = 'max-w-[60rem]'
const RECOUNT = 14 * 86400
const REFS = 8
const COLS = 'grid grid-cols-[1rem_minmax(0,1fr)_3.5rem_3.5rem] gap-x-2'
const LINK = 'relative z-10 font-mono text-accent hover:underline'
// Lines stand 24px apart, so a link in one is a 24px target; the surplus runs into the row's bottom padding, never over
// the name, which the arrows would then take for the nearest in line.
const PITCH = 'mb-[calc(1.375em-max(24px,1.375em))] leading-[max(24px,1.375em)]'
const REF = clsx(LINK, 'inline-block min-w-6')
// The hit area reaches up into the row's padding, clear of the links on the line below.
const FIX = clsx(
  LINK,
  "block min-h-5 after:absolute after:inset-x-0 after:-top-[4px] after:bottom-0 after:content-['']",
)
// On a phone the 44px button takes 24px of the row, its label on the last line.
const MORE =
  'relative z-10 min-h-6 min-w-6 flex-none cursor-pointer hover:text-fg phone:-mt-[16px] phone:-mb-[4px] phone:inline-flex phone:items-end phone:justify-center phone:pb-[4px]'

const ORDER: readonly ClassState[] = ['returned', 'sent', 'counted', 'filed']

const closedClass = (c: FindingClass) => !c.count_only && (c.state === 'resolved' || c.state === 'dismissed')
const underClass = (c: FindingClass) => !c.count_only && c.state === 'counted' && c.issues < ClassIssues

const rank = (c: FindingClass) => {
  if (c.count_only) return ORDER.length + 1
  return c.landed ? ORDER.length : ORDER.indexOf(c.state)
}

// The classes of the main list, what came back first and the count-only ones last.
const openClasses = (classes: FindingClass[]) =>
  classes.filter(c => !closedClass(c) && !underClass(c)).sort((a, b) => rank(a) - rank(b))

// How many classes wait for a rule or for its recount.
export const classesInWork = (classes: FindingClass[]) => openClasses(classes).filter(c => !c.count_only).length

const nameOf = (c: FindingClass) => c.name || c.key
const anchorOf = (c: FindingClass) => 'class-' + c.key
const issueHref = (id: number) => href('issues', 'issue', String(id))

type State = { icon: LucideIcon; tone?: Tone; word: string; more?: ReactNode }

function stateOf(c: FindingClass, now: number): State {
  if (c.count_only) return { icon: Hash, word: 'counted only' }
  switch (c.state) {
    case 'returned':
      return { icon: RotateCcw, tone: 'fail', word: 'came back', more: 'the rule did not help' }
    case 'sent':
      return {
        icon: Send,
        tone: 'work',
        word: 'sent',
        more: <>to supervisor {!!c.sent && <Age epoch={c.sent} />}</>,
      }
    case 'filed': {
      if (!c.landed) return { icon: CircleDot, word: 'issue open', more: c.was && <After was={c.was} /> }
      const due = c.landed + RECOUNT
      const more = due > now ? <Recount at={due} /> : 'recount due'
      return { icon: Clock, word: 'landed', more }
    }
    case 'resolved':
      return { icon: Check, tone: 'done', word: 'resolved' }
    case 'dismissed':
      return { icon: Ban, word: 'dismissed', more: c.why }
    default:
      return underClass(c)
        ? { icon: CircleDashed, word: '' }
        : { icon: Hourglass, word: 'waits for the weekly message' }
  }
}

const Recount = ({ at }: { at: number }) => (
  <>
    recount in <Until epoch={at} />
  </>
)

const After = ({ was }: { was: number }) => (
  <>
    after{' '}
    <a href={issueHref(was)} className={REF}>
      #{was}
    </a>
  </>
)

// `rest` is the first link past the cut.
const Issues = ({ ids, rest }: { ids: number[]; rest: RefObject<HTMLAnchorElement | null> }) => (
  <>
    {ids.map((id, n) => (
      <span key={id}>
        {n > 0 && ' '}
        <a ref={n === REFS ? rest : undefined} href={issueHref(id)} className={REF}>
          #{id}
        </a>
      </span>
    ))}
  </>
)

function ClassRow({ c }: { c: FindingClass }) {
  const panel = usePanel()
  const [all, setAll] = useState(false)
  const rest = useRef<HTMLAnchorElement>(null)
  const showAll = () => {
    flushSync(() => setAll(true))
    rest.current?.focus({ preventScroll: true })
  }
  const { icon: Icon, tone, word, more } = stateOf(c, useNow(60_000) / 1000)
  const fix = c.filed || c.was
  const items = (!c.count_only && c.items) || []
  const shown = all || items.length <= REFS + 1 ? items : items.slice(0, REFS)
  const hidden = items.length - shown.length
  const opens = fix || items.at(-1)
  const recounted = !!c.before && (c.state === 'returned' || c.state === 'resolved')
  const line = [
    word && (
      <ToneText key="word" tone={tone}>
        {word}
      </ToneText>
    ),
    more && <Wrap key="more">{more}</Wrap>,
    shown.length > 0 && <Issues key="items" ids={shown} rest={rest} />,
  ].filter(Boolean)
  const name = clsx(
    'min-w-0 font-mono text-title font-medium',
    panel ? 'break-words' : 'truncate phone:break-words phone:whitespace-normal',
  )
  return (
    <li
      id={anchorOf(c)}
      data-select-row
      className={clsx(
        COLS,
        'relative border-t border-line pt-1.5 pb-2.5 first:border-t-0 hover:bg-hover/60',
        panel ? 'px-3' : 'px-4',
      )}
    >
      <span className={clsx('flex h-5 items-center', tone ? clsx('t-' + tone, 'tone') : 'text-mute')}>
        <Icon aria-hidden className="size-3.5" />
      </span>
      {opens ? (
        <a
          data-list-row
          data-select
          data-act-name={nameOf(c)}
          href={issueHref(opens)}
          title={nameOf(c)}
          className={clsx(name, "after:absolute after:inset-0 after:content-['']")}
        >
          {nameOf(c)}
        </a>
      ) : (
        <span data-act-name={nameOf(c)} title={nameOf(c)} className={name}>
          {nameOf(c)}
        </span>
      )}
      <span className="flex items-center justify-end gap-1 self-start text-title tabular-nums">
        {recounted && (
          <>
            {c.before} <ArrowRight aria-label="to" className="size-3 flex-none text-mute" />{' '}
          </>
        )}
        {c.issues}
      </span>
      <span className="text-right text-title">
        {fix ? (
          <a href={issueHref(fix)} className={FIX}>
            #{fix}
          </a>
        ) : (
          <span className="text-faint" title="no issue yet">
            —
          </span>
        )}
      </span>
      {line.length > 0 && (
        <div className={clsx('col-span-3 col-start-2 flex items-end gap-x-1 text-meta text-mute', PITCH)}>
          <div className="min-w-0 break-words">
            {line.map((x, n) => (
              <span key={n}>
                {n > 0 && ' · '}
                {x}
              </span>
            ))}
          </div>
          {hidden > 0 && (
            <button type="button" onClick={showAll} title={`Show ${hidden} more issues`} className={MORE}>
              +{hidden}
            </button>
          )}
        </div>
      )}
    </li>
  )
}

function Rows({ rows }: { rows: FindingClass[] }) {
  const { shown, hidden, more } = useShown(rows, (c, anchor) => anchorOf(c) === anchor)
  return (
    <>
      <ul>
        {shown.map(c => (
          <ClassRow key={c.id} c={c} />
        ))}
      </ul>
      <ShowMore hidden={hidden} onShow={more} />
    </>
  )
}

function Counted() {
  const ran = useBoard()?.jobs.find(j => j.name === JOB)?.ran
  if (!ran) return null
  return (
    <>
      {' · counted '}
      <Age epoch={ran} />
    </>
  )
}

// The findings that repeat across issues: those in work and counted, then the closed ones and the rare ones in folds.
export function FindingClasses({ classes }: { classes: FindingClass[] }) {
  const panel = usePanel()
  const unfold = useCallback(
    (anchor: string) => {
      const c = classes.find(x => anchorOf(x) === anchor)
      if (!c) return undefined
      if (closedClass(c)) return CLOSED
      return underClass(c) ? UNDER : undefined
    },
    [classes],
  )
  useAnchorFlash(unfold)
  if (!classes.length) return <Empty compact={panel}>No finding class yet</Empty>
  const main = openClasses(classes)
  const closed = classes.filter(closedClass)
  const under = classes.filter(underClass)
  return (
    <>
      <div className={clsx(SECTION, panel ? 'border-b border-line' : 'card overflow-hidden')}>
        <div
          className={clsx(
            COLS,
            'border-b border-line text-label tracking-wide text-mute uppercase',
            panel ? 'px-3 py-1.5' : 'px-4 py-2',
          )}
        >
          <span className="col-span-2">
            Class
            <Counted />
          </span>
          <span className="text-right whitespace-nowrap">14 days</span>
          <span className="text-right">Fix</span>
        </div>
        {main.length > 0 ? <Rows rows={main} /> : <Empty compact>No class in {ClassIssues} issues yet</Empty>}
      </div>
      {closed.length > 0 && (
        <Section id={CLOSED} title="Closed" count={closed.length} className={SECTION}>
          <Rows rows={closed} />
        </Section>
      )}
      {under.length > 0 && (
        <Section id={UNDER} title={`Under ${ClassIssues} issues`} count={under.length} className={SECTION}>
          <Rows rows={under} />
        </Section>
      )}
    </>
  )
}
