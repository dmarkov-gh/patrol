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
  type MouseEvent,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import clsx from 'clsx'
import { Square } from 'lucide-react'
import { AnimatePresence } from 'motion/react'

import { agentKind, askOf, Critter, moodOf, sessionCritter, stepOf, toneOfMood } from '../scene/critter'
import { BulbScene } from '../scene/bulb'
import { CrewSlot, HeroBand, Pop } from '../scene/hero'
import { HeroPanel } from '../scene/hero-panel'
import { rowCap, RowShare } from '../scene/row-share'
import { useWindowWidth } from '../lib/panel'
import { usePanel } from '../lib/route'
import { useBoard } from '../lib/store'
import { Cmd, type CommandCall } from '../ui/cmd'
import { nearest, STEP } from '../ui/desk-keys'
import { Age } from '../ui/marks'
import { Empty } from '../ui/section'
import { ShowMore, useShown } from '../ui/windowed-list'
import { frameBlock } from '../app/blocks'
import { visible } from '../app/hooks'
import { edge } from '../app/key-echo'
import { crewEntries, featureOf, rolloutOf, sessionPage, type CrewScope, type Entry } from './families'
import {
  agentMarks,
  agentRole,
  agentTip,
  agentWhat,
  CREW_GRID,
  CrewMini,
  CrewModeToggle,
  CtxRing,
  modelLine,
  moodText,
  moodTone,
  shellName,
  shellTip,
  tipOf,
  TILE,
  TILE_LIVE,
  TileBody,
  TILES,
  useCrewMode,
  useSessionTip,
  type CrewItem,
  type CrewMode,
} from './tiles'
import { agentName, roleName } from '../lib/names'

import type { Board, RolloutRow, SessionRow } from '../lib/types'

export type Stop = CommandCall<'rollout-stop' | 'session-stop'> & { title: string; confirm: string }

export type View = {
  key: string
  name: string
  title: ReactNode
  role: string
  feature?: string
  noChip?: boolean
  profile?: string
  model?: string
  effort?: string
  epoch?: number
  tip: string
  idle: boolean
  ctx?: number
  tokens?: number
  hasRing: boolean
  desc: ReactNode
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

// `#ID what`, the id in the accent.
const issueTitle = (issue: string, what: string): ReactNode =>
  issue ? (
    <>
      <span className="font-mono font-normal text-accent">#{issue}</span> {what}
    </>
  ) : (
    what
  )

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
    const profile = s.kind === 'chat' ? s.profile : undefined
    return {
      key: e.key,
      name: sessionTitle(s),
      title: sessionTitle(s),
      role: roleOf(s),
      feature,
      noChip: s.kind === 'planner',
      profile,
      model: s.model,
      effort: s.effort,
      epoch: s.epoch,
      tip: sessionTip(s, feature),
      idle: mood === 'idle',
      ctx: s.ctx,
      tokens: s.tokens,
      hasRing: true,
      desc: (
        <>
          <span className={moodTone(mood)}>{moodText(s, mood)}</span>
          {profile && ` · ${profile}`}
        </>
      ),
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
      title: issueTitle(e.issue, what),
      role: agentRole(a),
      feature,
      model: a.model,
      effort: a.effort,
      epoch: a.epoch,
      tip: agentTip(a, e.issue, feature),
      idle: false,
      hasRing: false,
      desc: a.model,
      critter: size => <Critter kind={agentKind(a)} name={a.model} mood="busy" tone="work" size={size} />,
      ...leads,
    }
  }
  const sh = e.sh
  return {
    key: e.key,
    name: nameOf(e.issue, shellName(sh)),
    title: issueTitle(e.issue, shellName(sh)),
    role: 'shell',
    feature,
    epoch: sh.epoch,
    tip: shellTip(sh, e.issue, feature),
    idle: false,
    hasRing: false,
    desc: sh.cmd && sh.cmd !== shellName(sh) ? '$ ' + sh.cmd : undefined,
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

export function StopBtn({ stop, className }: { stop: Stop; className?: string }) {
  return (
    <Cmd
      {...stop}
      icon={<Square className="size-3 fill-current" />}
      title={stop.title}
      confirm={stop.confirm}
      className={clsx('justify-center', className)}
    />
  )
}

// The agent whose card is drawn, and how to open one from its button.
type Picking = { picked?: { key: string; menu: boolean }; onOpen: (key: string, el: HTMLElement) => void }

const buttonOf = (v: View, { picked, onOpen }: Picking, tip = v.tip) => ({
  ...agentMarks(v.key, picked?.key === v.key && picked.menu),
  onClick: (e: MouseEvent<HTMLElement>) => onOpen(v.key, e.currentTarget),
  title: picked?.key === v.key ? undefined : tip,
  'aria-label': tip,
})

function Tile({ v, picking }: { v: View; picking: Picking }) {
  // With a feature the chip has the second line to itself, and the third runs the tile's width, under Stop too.
  const parts = v.role === 'shell' ? [v.feature, v.desc] : [v.desc, v.feature]
  return (
    <div className={clsx(TILE, TILE_LIVE, v.feature && 'flex-wrap content-center gap-y-px', v.idle && 'opacity-50')}>
      <TileBody
        critter={v.critter(26)}
        title={
          <button
            type="button"
            {...buttonOf(v, picking, tipOf(v.tip, v.profile))}
            data-stretched
            className="block max-w-full cursor-pointer truncate text-left after:absolute after:inset-0 after:rounded-xl after:ring-accent after:content-[''] focus-visible:outline-none focus-visible:after:ring-2 aria-expanded:after:ring-2"
          >
            {v.title}
          </button>
        }
        chip={v.noChip || v.profile ? undefined : v.role}
        chipTone="t-idle"
        desc={v.feature ? undefined : v.desc}
        since={v.epoch ? <Age epoch={v.epoch} /> : undefined}
        end={v.stop && <StopBtn stop={v.stop} className="relative z-10" />}
        whole={!v.feature && v.hasRing && !v.profile}
        foot={
          v.feature && (
            <>
              {parts[0]}
              {parts[0] && parts[1] ? ' · ' : ''}
              {parts[1]}
            </>
          )
        }
      />
    </div>
  )
}

const CHIP = 'chip-t t-idle flex-none rounded-full px-1.5 font-mono text-10 leading-[15px]'

// One line: who, role, model and effort, a context ring for a session, age.
function Line({ v, picking }: { v: View; picking: Picking }) {
  const meta = modelLine(v.model, v.effort)
  return (
    <div
      className={clsx(
        'flex h-8 w-full min-w-0 items-center gap-2 border-t border-line first:border-t-0 hover:bg-hover phone:h-auto phone:min-h-[44px]',
        v.idle && 'opacity-50',
      )}
    >
      <button
        type="button"
        {...buttonOf(v, picking)}
        className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-2 text-left ring-accent ring-inset focus-visible:ring-2 focus-visible:outline-none aria-expanded:ring-2"
      >
        <span className="flex-none">{v.critter(22)}</span>
        <span className="min-w-0 flex-auto truncate text-12h font-semibold">{v.title}</span>
        <span className={CHIP}>{v.role}</span>
        {v.feature && <span className="flex-none text-meta text-mute">{v.feature}</span>}
        {/* The model is cut long before the title. */}
        {meta && (
          <span className={clsx('min-w-0 shrink-[1000] truncate text-meta text-mute', v.feature && '-ml-1')}>
            {v.feature && '· '}
            {meta}
          </span>
        )}
        {v.hasRing && <CtxRing ctx={v.ctx} />}
        {v.epoch ? <Age epoch={v.epoch} className="w-7 flex-none text-right text-time text-faint" /> : null}
      </button>
      {v.stop && <StopBtn stop={v.stop} className="flex-none" />}
    </div>
  )
}

const BAND_LINES = 6

type ListProps = { views: View[]; picking: Picking }

function Lines({ views, picking, band, className }: ListProps & { band: boolean; className?: string }) {
  const { shown, hidden, more } = useShown(views, undefined, band ? BAND_LINES : undefined)
  return (
    <div className={className}>
      {shown.map(v => (
        <Line key={v.key} v={v} picking={picking} />
      ))}
      <ShowMore flush hidden={hidden} onShow={more} />
    </div>
  )
}

const loadMenu = () => import('./crew-menu')
const AgentCard = lazy(() => loadMenu().then(m => ({ default: m.AgentCard })))
const CrewSettings = lazy(() => loadMenu().then(m => ({ default: m.CrewSettings })))

const agentAt = (t: EventTarget) => (t instanceof Element ? t.closest<HTMLElement>('[data-crew-agent]') : null)

type CrewListProps = {
  entries: Entry[]
  mode: CrewMode
  inset?: boolean
  // Those of a folded hero's row.
  mini?: { heads: number; onMore: () => void; more: boolean }
}

// The entries as pets, lines or critters. A press opens the agent's card with its actions; in Bridge the keyboard's
// focus alone shows its facts.
export function CrewList({ entries, mode, inset, mini }: CrewListProps) {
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
      <CrewRows views={views} mode={mode} inset={inset} mini={mini} picking={{ picked: v && picked, onOpen }} />
      {v && (
        <Suspense>
          <AgentCard key={v.key} v={v} at={picked.el} menu={picked.menu} onClose={() => setPicked(undefined)} />
        </Suspense>
      )}
    </div>
  )
}

function CrewRows({ views, picking, mode, inset, mini }: ListProps & Omit<CrewListProps, 'entries'>) {
  const panel = usePanel()
  const band = useContext(CrewSlot) !== undefined
  const { picked, onOpen } = picking
  if (mode === 'mini') {
    const items: CrewItem[] = views.map(v => ({
      key: v.key,
      tip: v.tip,
      icon: v.critter(22),
      idle: v.idle,
      open: el => onOpen(v.key, el),
      expanded: picked?.key === v.key && picked.menu,
      carded: picked?.key === v.key,
    }))
    return (
      <div className={clsx(inset && panel && 'px-3 py-2', inset && !panel && 'p-3')}>
        <CrewMini items={items} {...mini} />
      </div>
    )
  }
  if (mode === 'list')
    return (
      <Lines
        views={views}
        picking={picking}
        band={band}
        className={clsx(inset && panel && 'px-3', inset && !panel && 'px-4')}
      />
    )

  if (band) return <BandTiles views={views} picking={picking} />
  return (
    <div className={clsx(inset && !panel ? CREW_GRID : TILES, inset && (panel ? 'px-3 py-2' : 'p-3'))}>
      <AnimatePresence initial={false}>
        {views.map((v, i) => (
          <Pop key={v.key} i={i}>
            <Tile v={v} picking={picking} />
          </Pop>
        ))}
      </AnimatePresence>
    </div>
  )
}

const BAND_ROWS = 2

// The columns `el`'s grid lays out, read before paint and on each resize; null before the first read.
function useColumns(el: HTMLElement | null): number | null {
  const [n, setN] = useState<number | null>(null)
  useLayoutEffect(() => {
    if (!el) return
    const read = () => setN(getComputedStyle(el).gridTemplateColumns.split(' ').filter(Boolean).length)
    read()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(read)
    ro.observe(el)
    return () => ro.disconnect()
  }, [el])
  return n
}

// A Bridge hero's tiles at their Lookout width, two rows, then `+N` with the rest in its tip.
function BandTiles({ views, picking }: ListProps) {
  const [el, setEl] = useState<HTMLDivElement | null>(null)
  const cols = useColumns(el)
  const cap = cols ? cols * BAND_ROWS : Infinity
  const shown = views.length > cap ? views.slice(0, cap - 1) : views
  const rest = views.slice(shown.length)
  return (
    <div ref={setEl} className="grid grid-cols-[repeat(auto-fill,12.5rem)] gap-1.5">
      {/* A tile mounted before the count would animate out. */}
      {cols !== null && (
        <>
          <AnimatePresence initial={false}>
            {shown.map((v, i) => (
              <Pop key={v.key} i={i}>
                <Tile v={v} picking={picking} />
              </Pop>
            ))}
          </AnimatePresence>
          {rest.length > 0 && (
            <div
              title={rest.map(v => v.tip).join('\n')}
              className="flex items-center justify-center rounded-xl border border-line text-12 text-mute"
            >
              +{rest.length}
            </div>
          )}
        </>
      )}
    </div>
  )
}

type CrewBodyProps = { scope: CrewScope; hide?: (e: Entry) => boolean; mode: CrewMode }

function CrewBody({ scope, hide, mode }: CrewBodyProps) {
  const board = useBoard()
  const entries = crewEntries(board?.sessions ?? [], scope, board?.rollouts ?? []).filter(e => !hide?.(e))
  return <CrewList entries={entries} mode={mode} />
}

export const CREW_OFF = 'Lights out.'
export const CREW_ON = 'Still nobody.'

// A hero's crew: who works for it, as pets or lines; the mode is shared by every crew. A Bridge hero draws it in its
// CrewSlot, a folded one as heads and a `+N` that opens them all, whatever the mode.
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
    // A tile stays in the page while it animates out.
    const tile = at && was.root.contains(at) ? agentAt(at) : null
    const ended = tile && !here(tile.dataset.crewAgent)
    // Nobody pressed a key, so the page stays where the user scrolled it.
    if (!at || at === document.body || at === was.root || ended)
      void (frameBlock('crew', true) || frameBlock('hero', true))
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
  if (settings && !entries.length) setSettings(undefined)
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    const root = e.currentTarget
    if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
    if (!(e.target instanceof Node) || !root.contains(e.target)) return
    if (e.code === 'Space' && document.activeElement === root) setSettings(root)
    else if (!stepAgent(root, e.code)) return
    e.preventDefault()
  }
  const block = bridge && {
    'data-page-block': 'crew',
    'data-own-keys': 'ArrowUp ArrowDown ArrowLeft ArrowRight Escape',
    onKeyDown,
    ...focus,
  }
  const menu = settings && (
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
  const [mode, setMode] = useCrewMode()
  const [lit, setLit] = useState(false)
  if (open && (!folded || !entries.length)) setOpen(false)
  if (folded)
    return (
      entries.length > 0 && (
        <div {...block} data-crew-folded ref={setRoot} id={id} className="relative">
          <CrewList entries={entries} mode="mini" mini={{ heads, onMore: () => setOpen(o => !o), more: open }} />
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
              <CrewSlot.Provider value={undefined}>
                <CrewList entries={entries} mode="pets" inset />
              </CrewSlot.Provider>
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
  if (mode === 'mini')
    return (
      <div {...block} id={id} className="relative mt-2.5 flex items-center gap-2 border-t border-line pt-1.5">
        <div className="min-w-0 flex-1">
          <CrewBody scope={scope} hide={hide} mode={mode} />
        </div>
        <div className="flex-none">
          <CrewModeToggle value={mode} onChange={setMode} />
        </div>
        {menu}
      </div>
    )
  return (
    <div {...block} id={id} className="relative mt-2.5 border-t border-line pt-1.5">
      <div className="mb-1.5 flex items-center justify-between">
        <span className="text-label tracking-wide text-mute uppercase">Crew</span>
        <CrewModeToggle value={mode} onChange={setMode} />
      </div>
      <CrewBody scope={scope} hide={hide} mode={mode} />
      {menu}
    </div>
  )
}
