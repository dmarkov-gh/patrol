import type { ReactNode } from 'react'

import { ArrowUpRight, ChevronRight, Copy, LayoutGrid, List } from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'

import { KIT_ROUTE } from '../features/page'
import { SecurityChecks } from '../features/security'
import { run } from '../lib/api'
import { planKey } from '../lib/plans'
import { goHash, href, useAnchor } from '../lib/route'
import { useHealth, usePersistent } from '../lib/store'
import { Meta, ToneText } from '../rows/parts'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnRow } from '../ui/columns'
import { recordKey, type DeskAct } from '../ui/desk'
import { Actions, actMenu } from '../ui/menu'
import { Empty } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { goColumn, HOME, RowLine, useFoldKey, useStopKey } from './columns-parts'
import { Face } from './member-face'
import { CRITTERS_ROUTE, memberHref } from './patrol/feature-pages'
import { usePlanColumns } from './plans-columns'
import { MemberSearch, memberRows, useCoatDraw, useDirectory } from './team'
import { CRITTERS_VIEW, type CrittersView } from './team-data'
import {
  goKit,
  isPromptAt,
  memberMeta,
  MemberNotes,
  MemoryText,
  PromptText,
  tabOfAnchor,
  tabsOf,
  useMemberData,
  useMemberNow,
  useTabFlash,
  type AtWork,
  type MemberData,
} from './team-member'
import { MEMBER_TABS } from './team-route'

const AGENT_REM = 24
const FILES_REM = 18
const i = 'size-3.5'

// The keys of a member's actions by their labels.
const LETTERS: Partial<Record<string, string>> = { Message: 'i', Chat: 't', 'Go to chat': 't', Sketch: 'd' }

// Stands in for the member of a list that shows none.
const NOBODY: AtWork = {
  m: { role: '', kind: '', title: '', what: '' },
  runs: [],
  rollouts: [],
}

const nameOf = ({ m }: MemberData) => m.nick || m.title

const baseOf = (path: string) => path.split('/').at(-1) || path

const FileHead = ({ children }: { children: string }) => (
  <h2 title={children} className="truncate px-3 py-2 text-12 text-mute">
    {children}
  </h2>
)

type Now = ReturnType<typeof useMemberNow>

function stateOf({ working, away, off }: Now): ReactNode {
  if (off) return 'off'
  if (working) return <ToneText tone="work">working</ToneText>
  return away ? 'away' : 'idle'
}

const AgentHead = ({ d, now }: { d: MemberData; now: Now }) => (
  <div className="px-3 py-2">
    <div className="flex min-w-0 items-center gap-3">
      <Face m={d.m} runs={d.runs.length} size={36} />
      <h2 className="min-w-0 truncate text-prose font-medium">{nameOf(d)}</h2>
      <span className="min-w-0 flex-1 truncate text-12 text-mute">
        {d.m.nick && d.m.role + ' · '}
        {stateOf(now)}
      </span>
    </div>
    <div className="mt-2 flex flex-wrap items-center gap-1.5 empty:hidden">
      <Actions acts={now.acts} spacer={false} />
    </div>
    {now.line && <p className="mt-2 text-12h break-words">{now.line}</p>}
    <div className="mt-2 text-12 text-mute">
      <Meta items={memberMeta(d)} />
    </div>
    <MemberNotes d={d} />
  </div>
)

// A tab's content, its cards flat: the column is their frame.
function TabBody({ id, children }: { id: string; children: ReactNode }) {
  useTabFlash(id)
  return (
    <div
      data-tab={id}
      className="flex min-w-0 flex-col gap-3 pb-3 font-sans [&_.card]:!rounded-none [&_.card]:!border-x-0 [&_.card]:!border-t-0 [&_.card]:!bg-transparent [&_[data-page-head]]:px-3 [&_[data-page-head]]:pt-2"
    >
      {children}
    </div>
  )
}

const copyPath = (path: string): DeskAct => ({ label: 'Copy path', icon: <Copy className={i} />, copy: path })

const columnDrawn = (name: string) =>
  [...document.querySelectorAll<HTMLElement>('[data-column]')].some(x => x.dataset.column === name)

const writeBox = () => document.querySelector<HTMLElement>('[data-desk-detail] [data-tab="banter"] textarea')

// Focuses the member's message field, on its Banter tab where another one is open.
function useWrite(role: string, part?: string) {
  const writing = useRef(false)
  const landed = useEffectEvent(() => {
    if (writing.current && part === 'banter') writeBox()?.focus()
    writing.current = false
  })
  useEffect(() => landed(), [part])
  return () => {
    const box = writeBox()
    if (box) return box.focus()
    writing.current = true
    goHash(memberHref(role, 'banter'))
  }
}

// The member's tabs, then the UI kit, as rows of its column.
function tabRows(d: MemberData, tabs: ReturnType<typeof tabsOf>): ColumnRow[] {
  const rows = tabs.map((t): ColumnRow => ({
    key: t.id,
    title: t.label,
    href: memberHref(d.m.role, t.id),
    line: <RowLine title={t.label} count={t.count} mark={<ChevronRight className={i} />} />,
  }))
  if (!d.m.panels?.includes('kit')) return rows
  const line = <RowLine title="UI kit" mark={<ArrowUpRight className={i} />} />
  return [...rows, { key: 'kit', title: 'UI kit', href: href(...KIT_ROUTE), line, away: goKit }]
}

// The files of a member's Memory or Prompt tab as rows; a prompt file goes by its number.
function fileRows({ m, memory }: MemberData, tab: 'memory' | 'prompt'): (ColumnRow & { path: string })[] {
  const files = tab === 'memory' ? memory : (m.prompts ?? [])
  return files.map((path, n) => ({
    key: tab === 'memory' ? path : String(n),
    path,
    title: baseOf(path),
    label: 'read',
    href: tab === 'memory' ? memberHref(m.role, tab, path) : memberHref(m.role, String(n)),
    line: (
      <span title={path}>
        <RowLine title={baseOf(path)} mark={<ChevronRight className={i} />} />
      </span>
    ),
  }))
}

// Critters, a member, its tab and a file of it as columns under Patrol's hero; `route` is what follows the Critters
// page's own.
export function CrittersColumns({ route: [role, part, file] }: { route: string[] }) {
  const anchor = useAnchor()
  const list = useDirectory()
  const [q, setQ] = useState('')
  const [stored, setView] = usePersistent<CrittersView>(CRITTERS_VIEW, 'list')
  const gallery = stored === 'gallery'
  const draw = useCoatDraw(gallery)
  const members = memberRows(list, q, gallery ? 'gallery' : 'list', draw)

  const numbered = isPromptAt(part)
  const tabAt = numbered ? 'prompt' : part
  const fileAt = numbered ? part : file
  const agentId = (r: string) => 'agent:' + r
  const filesId = (r: string, tab: string) => `files:${r}:${tab}`
  const planAt = role && file && tabAt === 'plans' ? planKey({ agent: role, slug: file }) : undefined
  const { picks, pick, hold } = useColumnPicks({
    critters: role,
    ...(role && { [agentId(role)]: tabAt, [filesId(role, tabAt ?? '')]: planAt ?? fileAt }),
  })
  const shown = role ?? (members.find(m => m.key === picks.critters) ?? members.at(0))?.key ?? ''
  const { d, reads, memoryErr, plansErr } = useMemberData(shown)
  const { gone } = useHealth()
  // Where a launch key left for the agent's column, to go back to when the launch is cancelled.
  const left = useRef<{ role: string; href: string }>(undefined)
  useEffect(() => {
    if (part || role !== left.current?.role) left.current = undefined
  }, [role, part])
  const onLaunchClose = (cancelled: boolean) => {
    const from = left.current?.href
    left.current = undefined
    if (cancelled && from) goColumn(from, true)
  }
  // With several runs each has its own Stop, and Close chat takes no key.
  const single = (d?.runs.length ?? 0) < 2
  const capOf = (label: string) => {
    const letter = label === 'Stop' || (label === 'Close chat' && single) ? 'x' : LETTERS[label]
    return letter && recordKey(letter)
  }
  const now = useMemberNow(d ?? NOBODY, capOf, onLaunchClose)

  // An anchor of the member lives on a tab.
  const anchored = role && !part && anchor ? tabOfAnchor(anchor, role) : undefined
  const to = anchored && MEMBER_TABS.includes(anchored) ? `${memberHref(shown, anchored)}#${anchor}` : undefined
  useEffect(() => {
    if (to) location.replace(to)
  }, [to])

  const write = useWrite(shown, part)

  const flip = () => setView(gallery ? 'list' : 'gallery')
  const fold = useFoldKey()
  const offered = actMenu(now.acts).filter(a => !a.info)
  const halting = single ? offered.find(a => a.cmd === 'session-stop' || a.cmd === 'rollout-stop') : undefined
  const stopKey = useStopKey(
    shown,
    halting && {
      label: halting.label,
      confirm: halting.confirm,
      run: () => {
        if (halting.cmd) void run(halting.cmd, halting.args)
      },
    },
  )
  const stopKeys: ColumnKey[] = halting ? [{ ...stopKey, hint: true }] : []
  const acts = offered.map((a): DeskAct => {
    const own = { ...a, letter: a === halting ? 'x' : LETTERS[a.label] }
    // A closing menu gives the focus back first.
    const later = () => void requestAnimationFrame(write)
    return a.label === 'Message' ? { ...own, href: undefined, onSelect: later } : own
  })
  const actKeys = acts.flatMap(({ letter, label, disabled, onSelect, ...a }): ColumnKey[] =>
    // `x` asks for a second press: `stopKey` takes it.
    letter && letter !== 'x'
      ? [
          {
            letter,
            label,
            run: () => {
              if (disabled) return disabled
              if (label === 'Message') write()
              else if (onSelect) {
                // A launch opens at its button in the agent's column, which may be a spine.
                if (!columnDrawn(shown)) {
                  left.current = { role: shown, href: location.hash }
                  goHash(memberHref(shown))
                }
                onSelect()
              } else if (a.cmd) void run(a.cmd, a.args)
            },
          },
        ]
      : [],
  )
  const contentKeys = (hint = false): ColumnKey[] => [
    ...(d?.card ? [{ letter: 'i', label: 'write', hint, run: write }] : []),
    ...actKeys.filter(k => k.letter !== 'i'),
    ...stopKeys,
    fold,
  ]

  const plans = usePlanColumns({
    id: filesId(shown, 'plans'),
    title: 'Plans',
    href: memberHref(shown, 'plans'),
    rem: FILES_REM,
    shares: true,
    head: <FileHead>PLANS</FileHead>,
    plans: reads.includes('plans') || !d ? null : d.plans,
    err: plansErr,
    at: tabAt === 'plans' ? planAt : undefined,
    picks,
    hrefOf: p => memberHref(p.agent, 'plans', p.slug),
    keys: contentKeys(),
  })

  const columns: Column[] = [
    {
      id: 'critters',
      name: 'critters',
      title: 'Critters',
      href: href(...CRITTERS_ROUTE),
      rows: members,
      grid: gallery,
      find: { q, setQ },
      keys: [
        { letter: 'g', label: gallery ? 'list view' : 'gallery', hint: true, run: flip },
        fold,
        ...actKeys,
        ...stopKeys,
      ],
      acts: members.length ? acts : [],
      body: members.length ? undefined : <p className="px-3 py-3 text-12h text-faint">Nobody matches.</p>,
      head: (
        <MemberSearch
          q={q}
          onQ={setQ}
          list={list}
          right={
            <button
              type="button"
              onClick={flip}
              className="inline-flex h-7 flex-none cursor-pointer items-center gap-1.5 rounded-lg border border-line px-2.5 text-12 hover:bg-hover"
            >
              {gallery ? <List className={i} /> : <LayoutGrid className={i} />}
              {gallery ? 'List' : 'Gallery'}
              {recordKey('g')}
            </button>
          }
        />
      ),
    },
  ]

  const memberColumns = (): Column[] => {
    if (!d) {
      if (!role) return []
      return [
        { id: agentId(role), name: role, title: role, href: memberHref(role), body: <Empty>No such member</Empty> },
      ]
    }
    const tabs = tabsOf(d, { file: 0, showFile: false })
    const rows = tabRows(d, tabs)
    const agent: Column = {
      id: agentId(shown),
      name: shown,
      title: nameOf(d),
      href: memberHref(shown),
      rem: AGENT_REM,
      head: <AgentHead d={d} now={now} />,
      rows,
      keys: [...actKeys, ...stopKeys, fold],
      acts,
      actsOf: nameOf(d),
      loading: reads.length > 0,
    }
    if (!role) return [agent]
    const tab = tabAt ?? (rows.find(r => r.key === picks[agent.id]) ?? rows.at(0))?.key ?? ''
    const found = tabs.find(t => t.id === tab)
    return [agent, ...contentColumns(d, tab, found)]
  }

  const contentColumns = (of: MemberData, tab: string, found?: ReturnType<typeof tabsOf>[number]): Column[] => {
    if (tab === 'plans') return plans.columns
    const none = reads.includes(tab) ? <Skeleton /> : <Empty>{memoryErr || 'Nothing here now.'}</Empty>
    if (tab !== 'memory' && tab !== 'prompt') {
      if (tab === 'kit')
        return [{ id: 'kit', name: 'kit', title: 'UI kit', href: '', body: <Empty>Opens on a page of its own.</Empty> }]
      const body = tab === 'security' && found ? <SecurityChecks /> : (found?.body ?? none)
      return [
        {
          id: `tab:${shown}:${tab}`,
          name: tab,
          title: found?.label ?? tab,
          href: memberHref(shown, tab),
          body: <TabBody id={tab}>{body}</TabBody>,
          keys: contentKeys(tab === 'banter'),
          acts,
          actsOf: nameOf(of),
        },
      ]
    }
    const rows = fileRows(of, tab)
    const id = filesId(shown, tab)
    const picked = tabAt
      ? (rows.find(r => r.key === (fileAt ?? picks[id])) ?? (fileAt ? undefined : rows.at(0)))
      : undefined
    // Until the list is read, the address alone names the file.
    const unread = reads.includes(tab) || !!memoryErr
    const path = picked?.path ?? (tab === 'memory' && unread ? fileAt : undefined)
    const label = tab === 'memory' ? 'Memory' : 'Prompt'
    const files: Column = {
      id,
      name: tab,
      title: label,
      href: memberHref(shown, tab),
      rem: FILES_REM,
      shares: true,
      head: <FileHead>{label.toUpperCase()}</FileHead>,
      rows: rows.length ? rows : undefined,
      body: rows.length ? undefined : none,
      keys: contentKeys(),
      acts: path ? [copyPath(path)] : [],
    }
    if (!path && !fileAt) return [files]
    const text = tab === 'memory' ? <MemoryText agent={shown} path={path ?? ''} /> : <PromptText path={path ?? ''} />
    return [
      files,
      {
        id: `text:${shown}:${tab}`,
        name: path ? baseOf(path) : 'file',
        title: path ? baseOf(path) : 'File',
        href: picked?.href ?? memberHref(shown, ...(numbered ? [fileAt ?? ''] : [tab, fileAt ?? ''])),
        head: path && <FileHead>{path}</FileHead>,
        body: path ? <div className="font-sans">{text}</div> : <Empty>No such file</Empty>,
        keys: contentKeys(),
        acts: path ? [copyPath(path)] : [],
      },
    ]
  }

  columns.push(...memberColumns())
  const depth = [role, tabAt, fileAt].filter(x => x !== undefined).length
  return (
    <Columns
      columns={columns}
      at={Math.min(depth, columns.length - 1)}
      home={HOME}
      picks={{ ...picks, ...plans.picks }}
      onPick={pick}
      onShow={hold}
      onGo={goColumn}
      keys={!gone}
    />
  )
}
