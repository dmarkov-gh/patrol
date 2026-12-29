import {
  lazy,
  Suspense,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import clsx from 'clsx'
import { Square } from 'lucide-react'

import { agentKind, askOf, Critter, moodOf, sessionCritter, stepOf, toneOfMood } from '../scene/critter'
import { BulbScene } from '../scene/bulb'
import { CrewSlot, HeroBand } from '../scene/hero'
import { HeroPanel } from '../scene/hero-panel'
import { rowCap, RowShare } from '../scene/row-share'
import { useWindowWidth } from '../lib/panel'
import { usePanel } from '../lib/route'
import { useBoard } from '../lib/store'
import { Cmd, type CommandCall } from '../ui/cmd'
import { nearest, STEP } from '../ui/desk-keys'
import { Empty } from '../ui/section'
import { frameBlock } from '../app/blocks'
import { visible } from '../app/hooks'
import { edge, noAction } from '../app/key-echo'
import { crewEntries, featureOf, rolloutOf, sessionPage, type CrewScope, type Entry } from './families'
import {
  agentRole,
  agentTip,
  agentWhat,
  CrewMini,
  moodText,
  moodTone,
  shellName,
  shellTip,
  useSessionTip,
  type CrewItem,
} from './tiles'
import { agentName, roleName } from '../lib/names'

import type { Board, RolloutRow, SessionRow } from '../lib/types'

export type Stop = CommandCall<'rollout-stop' | 'session-stop'> & { title: string; confirm: string }

export type View = {
  key: string
  name: string
  role: string
  state?: ReactNode
  feature?: string
  profile?: string
  command?: string
  model?: string
  effort?: string
  epoch?: number
  tip: string
  idle: boolean
  ctx?: number
  tokens?: number
  critter: (size: number) => ReactNode
  page?: string
  terminal?: string // the session whose tab it runs in
  stop?: Stop
}

function sessionTitle(s: SessionRow) {
  const st = stepOf(s)
  return st ? '#' + st.item : agentName(askOf(s) ?? s.name)
}

function roleOf(s: SessionRow) {
  if (s.kind === 'planner') return 'Planner'
  const ask = askOf(s)
  if (ask) return agentName(ask)
  const st = stepOf(s)
  if (st) return roleName(st.role)
  return s.kind === 'step' ? 'agent' : roleName(s.kind)
}

const nameOf = (issue: string, what: string) => (issue ? `#${issue} ${what}` : what)

function viewOf(e: Entry, board: Board | null, sessionTip: ReturnType<typeof useSessionTip>): View {
  const rollouts = board?.rollouts ?? []
  const feature = featureOf(e, board)
  // An agent or a shell leads where its session does.
  const host = e.type === 'session' ? e.s : e.parent
  const leads = {
    page: sessionPage(host, rollouts),
    terminal: host.state === 'running' && !host.call ? host.name : undefined,
  }
  if (e.type === 'session') {
    const s = e.s
    const mood = moodOf(s, board)
    const state = moodText(s, mood)
    return {
      key: e.key,
      name: sessionTitle(s),
      role: roleOf(s),
      state: state ? <span className={moodTone(mood)}>{state}</span> : undefined,
      feature,
      profile: s.kind === 'chat' ? s.profile : undefined,
      model: s.model,
      effort: s.effort,
      epoch: s.epoch,
      tip: sessionTip(s, feature),
      idle: mood === 'idle',
      ctx: s.ctx,
      tokens: s.tokens,
      critter: size => <Critter {...sessionCritter(s)} mood={mood} tone={toneOfMood(mood)} size={size} />,
      ...leads,
      stop: stopOf(s, rollouts),
    }
  }
  if (e.type === 'agent') {
    const a = e.a
    const step = agentKind(a) === 'pipeline' ? board?.steward.issues.find(x => String(x.id) === e.issue)?.stage : ''
    const what = agentWhat(a) || step || (e.issue ? '' : agentRole(a))
    return {
      key: e.key,
      name: nameOf(e.issue, what),
      role: agentRole(a),
      feature,
      model: a.model,
      effort: a.effort,
      epoch: a.epoch,
      tip: agentTip(a, e.issue, feature),
      idle: false,
      critter: size => <Critter kind={agentKind(a)} name={a.model} mood="busy" tone="work" size={size} />,
      ...leads,
    }
  }
  const sh = e.sh
  return {
    key: e.key,
    name: nameOf(e.issue, shellName(sh)),
    role: 'shell',
    feature,
    command: sh.cmd !== shellName(sh) ? sh.cmd : undefined,
    epoch: sh.epoch,
    tip: shellTip(sh, e.issue, feature),
    idle: false,
    critter: size => <Critter kind="robot" name={sh.id} mood="busy" tone="work" size={size} />,
    ...leads,
  }
}

const STOP_TEXT: Record<string, string> = {
  planner: 'End the planner now without saving? It stays stopped until you start it.',
  item: 'Stop the session? Its item waits for your Resume.',
}

export function stopOf(s: SessionRow, rollouts: RolloutRow[]): Stop | undefined {
  if (s.state !== 'running') return undefined
  if (s.kind === 'rollout') {
    const r = rolloutOf(s, rollouts)
    return r?.can.stop
      ? { cmd: 'rollout-stop', args: { id: r.id }, title: 'Stop ' + s.name, confirm: 'End the running check?' }
      : undefined
  }
  const confirm = STOP_TEXT[s.kind === 'planner' ? 'planner' : s.name.split(':')[0]] ?? 'Stop the session?'
  return { cmd: 'session-stop', args: { name: s.name }, title: 'Stop ' + s.name, confirm }
}

export function StopBtn({ stop, className, cue }: { stop: Stop; className?: string; cue?: ReactNode }) {
  return (
    <Cmd
      {...stop}
      icon={<Square className="size-3 fill-current" />}
      cue={cue}
      title={stop.title}
      confirm={stop.confirm}
      className={clsx('justify-center', className)}
    />
  )
}

const loadMenu = () => import('./crew-menu')
const AgentCard = lazy(() => loadMenu().then(m => ({ default: m.AgentCard })))
const CrewSettings = lazy(() => loadMenu().then(m => ({ default: m.CrewSettings })))

const agentAt = (t: EventTarget) => (t instanceof Element ? t.closest<HTMLElement>('[data-crew-agent]') : null)

type CrewListProps = {
  entries: Entry[]
  inset?: boolean
  // Those of a folded hero's row.
  mini?: { heads: number; onMore: () => void; more: boolean }
}

// The entries as critters. A press opens the agent's card with its actions; in Bridge the keyboard's focus alone shows
// its facts.
export function CrewList({ entries, inset, mini }: CrewListProps) {
  const board = useBoard()
  const panel = usePanel()
  const sessionTip = useSessionTip()
  const [picked, setPicked] = useState<{ key: string; el: HTMLElement; menu: boolean }>()
  if (picked && !entries.some(e => e.key === picked.key)) setPicked(undefined)
  if (!entries.length) return <Empty>Nobody is in the office.</Empty>
  const views = entries.map(e => viewOf(e, board, sessionTip))
  const v = picked && views.find(x => x.key === picked.key)
  // WebKit focuses no button on a press, and the card hands the focus back to what held it.
  const onOpen = (key: string, el: HTMLElement) => {
    el.focus({ preventScroll: true })
    setPicked({ key, el, menu: true })
  }
  const items: CrewItem[] = views.map(x => ({
    key: x.key,
    tip: x.tip,
    icon: x.critter(22),
    idle: x.idle,
    open: el => onOpen(x.key, el),
    expanded: picked?.key === x.key && picked.menu,
    carded: picked?.key === x.key,
  }))
  return (
    <div
      role="presentation"
      className="contents"
      onPointerDown={() => void loadMenu()}
      onFocus={e => {
        const el = agentAt(e.target)
        const key = el?.dataset.crewAgent
        if (!key) return
        void loadMenu()
        if (!panel && el.matches(':focus-visible')) setPicked(p => (p?.menu ? p : { key, el, menu: false }))
      }}
      onBlur={() => setPicked(p => (p?.menu ? p : undefined))}
    >
      <div className={clsx(inset && (panel ? 'px-3 py-2' : 'p-3'))}>
        <CrewMini items={items} {...mini} />
      </div>
      {v && (
        <Suspense>
          <AgentCard key={v.key} v={v} at={picked.el} menu={picked.menu} onClose={() => setPicked(undefined)} />
        </Suspense>
      )}
    </div>
  )
}

export const CREW_OFF = 'Lights out.'
export const CREW_ON = 'Still nobody.'

// A hero's crew: who works for it, as critters. A Bridge hero draws it in its CrewSlot, a folded one with a `+N` that
// opens them all.
export function Crew(props: { scope: CrewScope; hide?: (e: Entry) => boolean; id?: string }) {
  const slot = useContext(CrewSlot)
  if (slot === undefined) return <CrewBlock {...props} />
  return slot && createPortal(<CrewBlock {...props} />, slot)
}

const CREW_STOP = '[data-crew-agent], [data-crew-more]'

// An arrow on an agent or a folded crew's `+N` takes the nearest one on its side; on the crew's frame it is the page's.
function stepAgent(root: HTMLElement, code: string): boolean {
  if (!STEP[code]) return false
  const all = visible(CREW_STOP, root)
  const at = all.find(a => a === document.activeElement)
  if (!at) return false
  const next = nearest(at, all, code)
  if (!next) edge(at)
  next?.focus({ preventScroll: true })
  next?.scrollIntoView?.({ block: 'nearest' })
  return true
}

// What of the crew holds the focus: the agent `key`, the `+N` or without either the frame `root` itself.
type Held = { root: HTMLElement; key?: string; more?: HTMLElement }

const inMenu = (el: EventTarget | null) => el instanceof Element && !!el.closest('[role="menu"]')

// The focus of a Bridge crew: when the agent or the `+N` that holds it goes, it goes to the crew's frame, to the hero's
// with nobody left, unless another control has taken it.
function useCrewFocus(entries: Entry[]) {
  const held = useRef<Held>(undefined)
  useEffect(() => {
    const was = held.current
    const here = (key?: string) => entries.some(e => e.key === key)
    const kept = was?.more ? was.more.isConnected : !was?.key || here(was.key)
    if (!was || (entries.length && kept)) return
    held.current = undefined
    const at = document.activeElement
    // Nobody pressed a key, so the page stays where the user scrolled it.
    if (!at || at === document.body || at === was.root) void (frameBlock('crew', true) || frameBlock('hero', true))
  })
  // The crew's menus are drawn elsewhere, yet their events come here too.
  const own = (e: FocusEvent<HTMLElement>) => e.currentTarget.contains(e.target)
  return {
    onFocus: (e: FocusEvent<HTMLElement>) => {
      if (!own(e)) return
      const root = e.currentTarget
      const key = agentAt(e.target)?.dataset.crewAgent
      const more = e.target.closest<HTMLElement>('[data-crew-more]') ?? undefined
      held.current = key || more || e.target === root ? { root, key, more } : undefined
    },
    onBlur: (e: FocusEvent<HTMLElement>) => {
      // The element stays active while the window has lost the focus.
      if (own(e) && document.activeElement !== e.target && !inMenu(e.relatedTarget)) held.current = undefined
    },
  }
}

// The marks and keys of a Bridge crew as a page block; `onCrew` opens a folded one's panel.
function useCrewKeys(entries: Entry[], onCrew?: () => void) {
  const bridge = useContext(CrewSlot) !== undefined
  const focus = useCrewFocus(entries)
  const [settings, setSettings] = useState<HTMLElement>()
  if (settings && (!entries.length || !onCrew)) setSettings(undefined)
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    const root = e.currentTarget
    if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
    if (!(e.target instanceof Node) || !root.contains(e.target)) return
    if (e.code === 'Space' && document.activeElement === root) {
      if (onCrew) setSettings(root)
      else noAction()
    } else if (!stepAgent(root, e.code)) return
    e.preventDefault()
  }
  const block = bridge && {
    'data-page-block': 'crew',
    'data-own-keys': 'ArrowUp ArrowDown ArrowLeft ArrowRight Escape',
    onKeyDown,
    ...focus,
  }
  const menu = settings && onCrew && (
    <Suspense>
      <CrewSettings at={settings} onCrew={onCrew} onClose={() => setSettings(undefined)} />
    </Suspense>
  )
  return { block, menu }
}

// How many of `total` heads a folded hero's row gives the crew.
function useRowHeads(total: number): number {
  const row = useContext(RowShare)
  const cap = rowCap(useWindowWidth())
  const report = row?.report
  useLayoutEffect(() => report?.('heads', { total }), [report, total])
  useLayoutEffect(() => () => report?.('heads', { total: 0 }), [report])
  return row ? row.share.heads : cap
}

function CrewBlock({ scope, hide, id }: { scope: CrewScope; hide?: (e: Entry) => boolean; id?: string }) {
  const board = useBoard()
  const entries = crewEntries(board?.sessions ?? [], scope, board?.rollouts ?? []).filter(e => !hide?.(e))
  const folded = !!useContext(HeroBand)?.folded
  const [open, setOpen] = useState(false)
  const { block, menu } = useCrewKeys(entries, folded ? () => setOpen(true) : undefined)
  const [root, setRoot] = useState<HTMLElement | null>(null)
  const heads = useRowHeads(folded ? entries.length : 0)
  const [lit, setLit] = useState(false)
  if (open && (!folded || !entries.length)) setOpen(false)
  if (folded)
    return (
      entries.length > 0 && (
        <div {...block} data-crew-folded ref={setRoot} id={id} className="relative">
          <CrewList entries={entries} mini={{ heads, onMore: () => setOpen(o => !o), more: open }} />
          {menu}
          {open && root && (
            <HeroPanel
              block="crew"
              label="Crew"
              count={entries.length}
              stops="[data-crew-agent]"
              at={root}
              onClose={() => setOpen(false)}
            >
              <CrewList entries={entries} inset />
            </HeroPanel>
          )}
        </div>
      )
    )
  if (!entries.length)
    return (
      <div
        id={id}
        title="Nobody is working here."
        className="relative mt-2.5 flex h-8 items-center gap-2 border-t border-line phone:mt-4 phone:h-auto phone:min-h-[44px]"
      >
        <span className="text-label tracking-wide text-mute uppercase">Crew</span>
        <span className="flex-1" />
        <BulbScene lit={lit} onToggle={() => setLit(v => !v)} />
        <span className={clsx('w-[5.25rem] truncate text-right text-meta', lit ? 'text-fg' : 'text-mute')}>
          {lit ? CREW_ON : CREW_OFF}
        </span>
      </div>
    )
  return (
    <div {...block} id={id} className="relative mt-2.5 border-t border-line pt-1.5">
      <CrewList entries={entries} />
      {menu}
    </div>
  )
}
