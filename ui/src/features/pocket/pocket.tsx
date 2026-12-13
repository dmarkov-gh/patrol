import clsx from 'clsx'
import { ChevronDown, ChevronRight, Hand, HardHat, Plus, ScanEye, Ship, type LucideIcon } from 'lucide-react'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'

import {
  Age,
  Dot,
  Empty,
  first,
  go,
  inWork,
  Meta,
  pageRoute,
  passkeyState,
  replaceRoute,
  routeOf,
  stepText,
  ToneText,
  useConfirmUntil,
  type IssueGroups,
  type IssueRow,
  type Tone,
} from '../../sdk'
import { PasskeyBlock } from '../remote'
import { Act, actKey, Line, Text, useActState, type PocketAct } from './act'
import { NewIssue, useDrafts } from './compose'
import { deskIssueOf, issueRoute, POCKET_PAGE } from './index'
import { IssueScreen, ScreenHead, StateText, stateWord } from './issue'
import { TabBar } from './tab-bar'

// A Your move row as the pocket page reads it: the text, the card's plain facts and what the phone may do with it.
export type PocketRow = {
  key: string | number
  verb: string
  title: string
  tip?: string
  to: string
  tone: Tone
  icon: ReactNode
  meta: ReactNode[]
  card?: {
    options?: string[]
    commands?: string[]
    facts?: Record<string, string>
    refs?: string[]
    act?: PocketAct
    mac?: string // why the phone does not take it, or not all of it
  }
  tally?: false
}

export type PocketGroup = [string, PocketRow[]]

// No line above the first visible group: the confirm line and the passkey block draw their own.
const HEAD =
  'border-line px-3 pt-4 pb-1 text-[11px] font-semibold uppercase tracking-wide text-mute [section:not([hidden])~section>&]:border-t'

type Open = (id: number) => void

// The issue a row leads to.
const issueIn = (row: PocketRow) => deskIssueOf(routeOf(row.to))

function Card({ row, state, onOpen }: { row: PocketRow; state: ReturnType<typeof useActState>; onOpen: Open }) {
  const { options = [], commands = [], facts = {}, refs = [], act, mac } = row.card ?? {}
  const factRows = Object.entries(facts)
  const issue = issueIn(row)
  return (
    <div className="flex flex-col gap-2 pr-3 pb-3 pl-10 text-[13px] text-mute">
      {row.tip && <p className="break-words whitespace-pre-wrap">{row.tip}</p>}
      {act?.kind === 'issue' && (
        <>
          <p>{act.lead}</p>
          <div className="text-fg">
            <Text>{act.question}</Text>
          </div>
        </>
      )}
      {!act && options.length > 0 && <p>Options: {options.join(' · ')}</p>}
      {refs.length > 0 && <p className="font-mono">{refs.join(' ')}</p>}
      {factRows.length > 0 && (
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 font-mono text-[12px]">
          {factRows.map(([k, v]) => (
            <div key={k} className="contents">
              <dt>{k}</dt>
              <dd className="break-words">{v}</dd>
            </div>
          ))}
        </dl>
      )}
      {commands.map(c => (
        <pre
          key={c}
          className="m-0 rounded-lg border border-line bg-raised px-2.5 py-1.5 font-mono text-[12px] leading-snug break-all whitespace-pre-wrap"
        >
          {c}
        </pre>
      ))}
      {issue !== undefined && (
        <button
          type="button"
          className="min-h-10 cursor-pointer self-start rounded-lg border border-line px-3 text-accent"
          onClick={() => onOpen(issue)}
        >
          Open #{issue} →
        </button>
      )}
      {act && <Act act={act} s={state} />}
      {(mac || !act) && <Line>Act on the Mac{mac && ': ' + mac}.</Line>}
    </div>
  )
}

function Row({ row, hidden, onOpen }: { row: PocketRow; hidden: boolean; onOpen: Open }) {
  const [open, setOpen] = useState(false)
  const state = useActState()
  const Chevron = open ? ChevronDown : ChevronRight
  const toggle = () => setOpen(o => !o)
  return (
    <li hidden={hidden} className="border-line [li:not([hidden])~&]:border-t">
      <div
        role="button"
        tabIndex={0}
        aria-expanded={open}
        className="flex cursor-pointer items-start gap-3 px-3 py-3 text-[13px] outline-none focus-visible:bg-hover"
        onClick={toggle}
        onKeyDown={e => {
          if (e.key !== 'Enter' && e.key !== ' ') return
          e.preventDefault()
          toggle()
        }}
      >
        <span className="mt-0.5 flex size-4 flex-none items-center justify-center">{row.icon}</span>
        <div className="min-w-0 flex-1">
          <span className={clsx('break-words', !open && 'line-clamp-3')}>
            <span className="font-medium">
              <ToneText tone={row.tone}>{row.verb}</ToneText>
            </span>{' '}
            {row.title}
          </span>
          <Meta items={row.meta} />
        </div>
        <Chevron aria-hidden className="mt-1 size-3.5 flex-none text-faint" />
      </div>
      {open && <Card row={row} state={state} onOpen={onOpen} />}
    </li>
  )
}

const ISSUES_SHOWN = 10

function IssueLine({ i, onOpen }: { i: IssueRow; onOpen: Open }) {
  const { text, tone } = stateWord(i)
  return (
    <li className="border-line [li~&]:border-t">
      <button
        type="button"
        className="flex w-full min-w-0 cursor-pointer items-start gap-3 px-3 py-3 text-left text-[13px] outline-none focus-visible:bg-hover"
        onClick={() => onOpen(i.id)}
      >
        <span className="mt-0.5 flex size-4 flex-none items-center justify-center">
          <Dot tone={tone} />
        </span>
        <span className="min-w-0 flex-1">
          <span className="line-clamp-2 font-medium break-words">{first(i.text)}</span>
          <Meta
            items={[
              <StateText key="state" text={text} tone={tone} />,
              <span key="id" className="font-mono text-accent">
                #{i.id}
              </span>,
              inWork(i) && stepText(i),
              <Age key="at" epoch={i.at} className="text-[11px] text-faint" />,
            ]}
          />
        </span>
      </button>
    </li>
  )
}

function IssueGroup({
  title,
  issues,
  hidden,
  onOpen,
}: {
  title: string
  issues: IssueRow[]
  hidden: boolean
  onOpen: Open
}) {
  const [all, setAll] = useState(false)
  const shown = all ? issues : issues.slice(0, ISSUES_SHOWN)
  return (
    <section hidden={hidden || !issues.length}>
      <h2 className={HEAD}>
        {title} · {issues.length}
      </h2>
      {!hidden && (
        <ul className="border-t border-line">
          {shown.map(i => (
            <IssueLine key={i.id} i={i} onOpen={onOpen} />
          ))}
        </ul>
      )}
      {issues.length > shown.length && (
        <button
          type="button"
          className="min-h-11 w-full cursor-pointer border-t border-line px-3 text-left text-[13px] text-mute"
          onClick={() => setAll(true)}
        >
          Show {issues.length - shown.length} more
        </button>
      )}
    </section>
  )
}

// `routes` are the first segments of a row's `to`; a tab without them holds every row.
const TABS: { id: string; label: string; icon: LucideIcon; routes?: string[]; empty: string }[] = [
  { id: 'all', label: 'Your move', icon: Hand, empty: 'Nothing waits for you.' },
  { id: 'issues', label: 'Issues', icon: HardHat, routes: ['issues'], empty: 'No issues wait for you.' },
  { id: 'tasks', label: 'Tasks', icon: Ship, routes: ['task', 'tasks'], empty: 'No tasks wait for you.' },
  { id: 'reviews', label: 'Reviews', icon: ScanEye, routes: ['reviews'], empty: 'No reviews wait for you.' },
]

const inTab = (row: PocketRow, { routes }: (typeof TABS)[number]) => !routes || routes.includes(row.to.split(/[/#]/)[2])

const minuteOf = (ms: number) =>
  new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })

// One line in both states, so the list under it holds still when the window opens or ends.
function ConfirmLine() {
  const until = useConfirmUntil()
  if (passkeyState() !== 'on') return null
  return (
    <p className="border-b border-line px-3 py-2 text-[11.5px] text-mute">
      {until ? (
        <>
          Read and Seen need no Face ID until <span className="tabular-nums">{minuteOf(until)}</span>
        </>
      ) : (
        'Read and Seen ask Face ID'
      )}
    </p>
  )
}

// True while the route before this one was the list, so the browser's back returns to it.
function useFromList(issue?: number) {
  const fromList = useRef(false)
  useLayoutEffect(
    () => () => {
      fromList.current = issue === undefined
    },
    [issue],
  )
  return fromList
}

// Floats over the rows at the right, 12px above the tab bar, and hides with it.
const NewIssueBtn = ({ onPress }: { onPress: () => void }) => (
  <div className="pointer-events-none fixed inset-x-0 bottom-[calc(4.25rem+var(--safe-bottom))] z-10 mx-auto flex w-full max-w-[430px] justify-end px-3 group-has-[textarea:focus]/pocket:hidden">
    <button
      type="button"
      className="pointer-events-auto flex min-h-12 cursor-pointer items-center gap-2 rounded-full border border-accent bg-raised pr-4 pl-3.5 text-[14px] font-medium text-accent shadow-lg shadow-black/40"
      onClick={onPress}
    >
      <Plus aria-hidden className="size-[18px]" />
      New issue
    </button>
  </div>
)

const ISSUE_GROUPS = [
  { key: 'work', title: 'In work' },
  { key: 'queued', title: 'Queued' },
  { key: 'landed', title: 'Landed' },
] as const

// The phone's page: the Your move rows in one column over its tab bar, a tap opening a row's short card; the Issues tab
// adds the other open issues and New issue. `issue` is the one open over the list, which stays mounted under it and
// under the new issue's form.
export function Pocket({ groups, issues, issue }: { groups: PocketGroup[]; issues: IssueGroups; issue?: number }) {
  const [picked, setPicked] = useState('all')
  const draftOf = useDrafts()
  const [composing, setComposing] = useState(false)
  if (composing && issue !== undefined) setComposing(false)
  const covered = composing || issue !== undefined
  const tab = TABS.find(t => t.id === picked) ?? TABS[0]
  const rows = groups.flatMap(([, r]) => r)
  const tabs = TABS.map(t => ({
    id: t.id,
    label: t.label,
    icon: t.icon,
    count: rows.filter(r => r.tally !== false && inTab(r, t)).length,
  }))
  const root = useRef<HTMLDivElement>(null)
  const scrolls = useRef(new Map<string, number>())
  const scroller = () => root.current?.closest('main')
  useLayoutEffect(() => {
    const main = scroller()
    if (main) main.scrollTop = covered ? 0 : (scrolls.current.get(tab.id) ?? 0)
  }, [tab.id, issue, covered])
  const fromList = useFromList(issue)
  const keepScroll = () => scrolls.current.set(tab.id, scroller()?.scrollTop ?? 0)
  const open = (id: number) => {
    keepScroll()
    go(...issueRoute(id))
  }
  const compose = () => {
    keepScroll()
    setComposing(true)
  }
  const onForm = useRef(false)
  useLayoutEffect(() => {
    onForm.current = composing
    return () => {
      onForm.current = false
    }
  }, [composing])
  // A send may end after the user left the form.
  const filed = (id: number) => {
    if (onForm.current) go(...issueRoute(id))
  }
  const back = () => (fromList.current ? history.back() : replaceRoute(...pageRoute(POCKET_PAGE)))
  const pick = (id: string) => {
    const main = scroller()
    if (!main) return setPicked(id)
    if (id === tab.id) main.scrollTop = 0
    else scrolls.current.set(tab.id, main.scrollTop)
    setPicked(id)
  }
  const shown = groups.filter(([, r]) => r.some(row => inTab(row, tab))).map(([label]) => label)
  const headless = shown.length === 1 && shown[0] === tab.label
  const waiting = new Set(rows.map(issueIn))
  const others = ISSUE_GROUPS.map(g => ({ ...g, issues: issues[g.key].filter(i => !waiting.has(i.id)) }))
  const listed = tab.id === 'issues' && others.some(g => g.issues.length)
  const creates = tab.id === 'issues'
  return (
    // What the page draws after Pocket hides under the form and, on a tab with New issue, ends above the button.
    <div
      ref={root}
      className={clsx(
        'group/pocket mx-auto w-full max-w-[430px] pb-6',
        composing && '[&~*]:hidden',
        creates && '[&~*]:mb-[4.25rem]',
      )}
    >
      {issue !== undefined && (
        <IssueScreen key={issue} id={issue} back={tab.label} onBack={back} draft={draftOf(issue)} />
      )}
      {composing && (
        <>
          <ScreenHead back={tab.label} onBack={() => setComposing(false)}>
            New issue
          </ScreenHead>
          <NewIssue s={draftOf('new')} onFiled={filed} />
        </>
      )}
      {/* The list under a screen and a row outside the tab are hidden, never unmounted: texts and armed sends stay. */}
      <div hidden={covered}>
        <ConfirmLine />
        <TabBar tabs={tabs} value={tab.id} onChange={pick} label="Your move" />
        {creates && <NewIssueBtn onPress={compose} />}
        <PasskeyBlock />
        {groups.map(([label, group], g) => (
          <section key={label + g} hidden={!group.some(r => inTab(r, tab))}>
            {!headless && <h2 className={HEAD}>{label}</h2>}
            <ul className={clsx(!headless && 'border-t border-line')}>
              {group.map(r => (
                <Row key={r.key + ' ' + actKey(r.card?.act)} row={r} hidden={!inTab(r, tab)} onOpen={open} />
              ))}
            </ul>
          </section>
        ))}
        {others.map(g => (
          <IssueGroup key={g.key} title={g.title} issues={g.issues} hidden={tab.id !== 'issues'} onOpen={open} />
        ))}
        {!shown.length && !listed && <Empty>{tab.empty}</Empty>}
      </div>
    </div>
  )
}
