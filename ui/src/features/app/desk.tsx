import type { ReactNode } from 'react'

import clsx from 'clsx'
import { Eye, LayoutGrid, List, Plus } from 'lucide-react'
import { Suspense, useEffect, useEffectEvent, useLayoutEffect, useState } from 'react'

import {
  Actions,
  actMenu,
  Age,
  asCall,
  Cmd,
  CRITTERS_ROUTE,
  DeskButton,
  DeskFeedPane,
  DeskGroups,
  DeskRecord,
  DeskShell,
  edge,
  ENGINE_ROUTE,
  featureHref,
  FILTER_ID,
  FlatBlocks,
  GARAGE_ROUTE,
  go,
  goHash,
  href,
  jobDown,
  members,
  Meta,
  openSession,
  pageRoute,
  RecordBox,
  recordHref,
  recordKey,
  run,
  RUNTIME_ROUTE,
  shownRows,
  Skeleton,
  stepOf,
  ToneText,
  unavailable,
  useAvailable,
  useDesk,
  useDeskArm,
  useLoadedBoard,
  usePersistent,
} from '../../sdk'
import {
  AskButton,
  causeActs,
  CauseBody,
  causeKey,
  checkAct,
  CRITTERS_VIEW,
  DeskPins,
  DevkubeLine,
  EventRows,
  holderOf,
  instructionsBrief,
  LazyInstructions,
  pinActs,
  pinsFold,
  pinsOf,
  pinsOrder,
  pinsPlace,
  PinsSkeleton,
  runsByMember,
  seenSeqs,
  settingItems,
  Timeline,
  UNPIN,
} from '../../sdk/patrol'
import { linkParts, useLinks, type Links } from './activity'
import { noticeActs, noticesOf } from './alerts'
import {
  causesOf,
  firstPick,
  groupId,
  instructionCounts,
  landingOf,
  LINKS,
  listed,
  patrolViews,
  SECTIONS,
  sectionTitle,
  withRuntime,
  type DeskSection,
  type LinkPage,
  type PatrolItem,
  type PatrolView,
} from './desk-rows'
import { asleepTitle, problemGroups } from './engine'
import { runtimeParts, RuntimeReply, upNow, useRuntime } from './runtime'

import type { Act, ActList, Board, Cause, DeskAct, FeatureRow } from '../../sdk'
import type { CrittersView } from '../../sdk/patrol'

const VIEWS: PatrolView[] = ['home', 'engine', 'activity']
const PREFIX = 'desk:patrol:'
const i = 'size-3.5'

// `short` names the act on its button.
type RowAct = DeskAct & Pick<Act, 'id'> & { short?: string }

// What Enter may run on a cause or a notice, by the act's id.
const MAIN_ACTS = ['fix', 'rule', 'seen', 'dismiss', 'ask']

// How many of a record's actions stand in its head as buttons, more on a cause.
const SLOTS = 2
const CAUSE_SLOTS = 3

type Block = 'Garage' | 'Engine' | 'Runtime' | 'Pins'
const BLOCKS: Block[] = ['Garage', 'Engine', 'Runtime', 'Pins']

const blockRoute = (block: Block) =>
  ({ Garage: GARAGE_ROUTE, Engine: ENGINE_ROUTE, Runtime: RUNTIME_ROUTE, Pins: ['patrol', 'pins'] })[block]

const BLOCK_OF: Partial<Record<PatrolItem['kind'], Block>> = {
  cause: 'Garage',
  feature: 'Engine',
  check: 'Engine',
  job: 'Engine',
  ready: 'Engine',
  runtime: 'Runtime',
}

const BLOCK_OF_GROUP: Partial<Record<string, Block>> = {
  garage: 'Garage',
  engine: 'Engine',
  features: 'Engine',
  runtime: 'Runtime',
}

const openAct = (label: string, to: string): RowAct => ({ label, icon: <LayoutGrid className={i} />, href: to })

const openFull = (block: Block): RowAct => ({
  ...openAct(`Open ${block} in full`, href(...blockRoute(block))),
  letter: 'o',
})

const jobsOf = (b: Board) => [...b.jobs, ...(b.other_jobs ?? [])]

const problemOf = (b: Board, r: PatrolItem) =>
  problemGroups(b)
    .flatMap(([, list]) => list)
    .find(x => x.kind === r.kind && x.key === r.of)

// The feature a row is about, whose events are its feed.
function featureOfRow(b: Board, r: PatrolItem, cause?: Cause): FeatureRow | undefined {
  const name = cause?.feature ?? problemOf(b, r)?.feature ?? (r.kind === 'feature' ? r.of : undefined)
  return b.features?.find(f => f.name === name)
}

// The full page of a section; Instructions opens at the first one that waits for the user.
function sectionHref(b: Board, section: DeskSection): string {
  if (section === 'pins') return href(...blockRoute('Pins'))
  if (section === 'critters') return href(...CRITTERS_ROUTE)
  const { anchor } = instructionsBrief(b.instructions, b.instruction_use ?? [])
  return href(...pageRoute('instructions')) + (anchor ? '#' + anchor : '')
}

// `keyed`: the button shows the act's key in the icon's place.
function headButton(a: RowAct, solid: boolean, keyed?: boolean): ReactNode {
  const lead = keyed && a.letter ? recordKey(a.letter) : a.icon
  if (a.href)
    return (
      <a
        href={a.href}
        className={clsx(
          'inline-flex h-7 min-w-0 items-center gap-1.5 rounded-lg px-2.5 text-12 font-medium whitespace-nowrap',
          solid
            ? 'bg-accent text-[var(--on-accent)] hover:brightness-110'
            : 'border border-line bg-panel hover:bg-hover',
        )}
      >
        {lead}
        <span className="truncate">{a.short ?? a.label}</span>
      </a>
    )
  const look = { label: a.short ?? a.label, icon: lead, solid, confirm: a.confirm, title: a.disabled ?? a.title }
  const call = a.cmd && asCall(a.cmd, a.args)
  if (call) return <Cmd {...call} {...look} inert={!!a.disabled} track={false} />
  return a.onSelect && <Cmd cmd="" {...look} inert={!!a.disabled} local={keyed} onPress={a.onSelect} />
}

// The `x` cap on the button that key presses.
const capped = (a: RowAct): RowAct =>
  a.letter === 'x'
    ? {
        ...a,
        icon: (
          <>
            {recordKey('x')}
            {a.icon}
          </>
        ),
      }
    : a

type Asking = { open: boolean; set: (open: boolean) => void }

// The record's actions, the first ones as buttons, what Enter runs solid; Ask past them keeps a hidden anchor for its
// launch.
const headActs = (b: Board, acts: RowAct[], main: string | undefined, cause: Cause | undefined, ask: Asking): Act[] =>
  acts.map((a, n): Act => {
    const shown = n < (cause ? CAUSE_SLOTS : SLOTS)
    if (a.id !== 'ask' || !cause) return { ...a, button: shown ? headButton(capped(a), a.label === main) : undefined }
    const launch = (
      <AskButton
        c={cause}
        b={b}
        labelled={shown}
        cap={recordKey('a')}
        open={ask.open}
        onOpenChange={ask.set}
        anchor={!shown}
      />
    )
    return shown ? { ...a, button: launch } : { ...a, button: undefined, anchor: launch }
  })

const LINE = 'text-meta leading-snug break-words text-mute'

const Refs = ({ label, names }: { label: string; names?: string[] }) =>
  !!names?.length && (
    <div className={LINE}>
      {label}{' '}
      {names.map((n, k) => (
        <span key={n}>
          {k > 0 && ' · '}
          <a href={featureHref(n)} className="t-accent tone hover:underline">
            {n}
          </a>
        </span>
      ))}
    </div>
  )

const Fact = ({ text, at }: { text: string; at?: number }) => (
  <div className={LINE}>
    {text}
    {!!at && (
      <>
        {' · '}
        <Age epoch={at} />
      </>
    )}
  </div>
)

function CheckText({ b, name }: { b: Board; name: string }) {
  const c = b.checks?.find(x => x.name === name)
  return c && <Fact text={[`check ${c.name} ${c.state}`, c.output].filter(Boolean).join(' · ')} at={c.since} />
}

function JobText({ b, name }: { b: Board; name: string }) {
  const j = jobsOf(b).find(x => x.name === name)
  return j && <Fact text={[`job ${j.label} ${j.state}`, j.error || j.output].filter(Boolean).join(' · ')} at={j.ran} />
}

const downChecks = (b: Board, feature: string) =>
  (b.checks ?? []).filter(c => c.features?.includes(feature) && c.state === 'down' && !c.resting)

// Run check for a check's row and for each failing check of a feature's row; a check with no period has no command.
function checkActs(b: Board, r: PatrolItem): RowAct[] {
  const own = r.kind === 'check' ? (b.checks ?? []).filter(c => c.name === r.of) : []
  const checks = (r.kind === 'feature' ? downChecks(b, r.of) : own).filter(c => c.every)
  return checks.map(({ name }) => {
    const act = checkAct(name)
    return { ...act, id: 'check-' + name, label: checks.length > 1 ? `${act.label} ${name}` : act.label }
  })
}

function FeatureBody({ b, f }: { b: Board; f: FeatureRow }) {
  const down = downChecks(b, f.name)
  const failing = jobsOf(b).filter(j => jobDown(j) && (j.feature || 'app') === f.name)
  const holder = holderOf(f, b.checks ?? [])
  return (
    <>
      {f.what && <p className="max-w-[60rem] text-body break-words">{f.what}</p>}
      {holder && <Fact text={holder} />}
      {f.asleep && <Fact text={asleepTitle(b, f.name)} />}
      {down.map(c => (
        <CheckText key={c.name} b={b} name={c.name} />
      ))}
      {failing.map(j => (
        <JobText key={j.name} b={b} name={j.name} />
      ))}
      <Refs label="Needs" names={f.needs} />
      <Refs label="Needed by" names={f.needed_by} />
      {f.name === 'kind' && (
        <div className="-mx-3">
          {(b.devkubes ?? []).map(r => (
            <DevkubeLine key={r.namespace} r={r} />
          ))}
        </div>
      )}
    </>
  )
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// What a section holds; the pins' Place and Fold as their menu rows name them now.
function SectionMeta({ b, section, settings }: { b: Board; section: DeskSection; settings: RowAct[] }) {
  if (section === 'pins') {
    const pins = b.pins ? plural(pinsOf(b.pins).length, 'pin') : 'loading'
    return <Meta items={[pins, ...settings.map(a => a.label.split(' → ')[0])]} />
  }
  if (section === 'instructions') {
    const { wait, over } = instructionCounts(b)
    return (
      <Meta
        items={[
          plural(b.instructions.length, 'instruction'),
          wait > 0 && (
            <ToneText key="wait" tone="you">
              {wait} waiting
            </ToneText>
          ),
          over > 0 && (
            <ToneText key="over" tone="fail">
              {over} over
            </ToneText>
          ),
        ]}
      />
    )
  }
  const runs = runsByMember(b.sessions, b.areas ?? [])
  const working = members().filter(m => runs.has(m.role)).length
  return <Meta items={[plural(members().length, 'role'), working > 0 && `${working} working`]} />
}

const RecordLine = ({ to, text, at }: { to: string; text: string; at?: number }) => (
  <a href={to} className="flex min-w-0 items-baseline gap-3 py-0.5 text-body hover:text-accent">
    <span className="min-w-0 flex-1 truncate" title={text}>
      {text}
    </span>
    {at && <Age epoch={at} className="flex-none text-time text-faint" />}
  </a>
)

// The counts of a link's page and the rows there that need a look.
function LinkBody({ links, page }: { links: Links; page: LinkPage }) {
  const parts = linkParts(links)
  const why = (reason?: string) => (reason ? ' · ' + reason : '')
  if (page === 'deliveries') {
    const stuck = (links.deliveries ?? []).filter(d => d.stuck).slice(0, shownRows())
    return (
      <>
        <Meta items={parts.deliveries.map(([n, word]) => `${n} ${word}`)} />
        {stuck.map(d => (
          <RecordLine
            key={d.id}
            to={recordHref('delivery', d.id)}
            text={`delivery ${d.id} to ${d.recipient}${why(d.reason)}`}
            at={d.at}
          />
        ))}
      </>
    )
  }
  if (page === 'subscriptions') {
    const failed = (links.subscriptions ?? []).filter(s => s.state === 'failed').slice(0, shownRows())
    return (
      <>
        <Meta items={parts.subscriptions.map(([n, word]) => `${n} ${word}`)} />
        {failed.map(s => (
          <RecordLine
            key={s.id}
            to={recordHref('subscription', s.id)}
            text={`subscription ${s.id} of ${s.subscriber}${why(s.reason)}`}
            at={s.created}
          />
        ))}
      </>
    )
  }
  return null
}

type PatrolDeskProps = {
  q: string
  setQ: (q: string) => void
  heroActs: ActList
  critters: ReactNode // the Critters page's list or gallery, which a feature does not import
  keys?: boolean
  pick?: string // the row a desk of the UI kit opens on
}

// Patrol's desk in Bridge under the hero: the blocks of the page as rows by view, the picked row with its actions and
// events, or the picked page whole, on the right. `keys` off keeps the UI kit's desks silent.
export function PatrolDesk({ q, setQ, heroActs, critters, keys = true, pick }: PatrolDeskProps) {
  const b = useLoadedBoard()
  const links = useLinks()
  const can = useAvailable()
  const [asking, setAsking] = useState('')
  const [pinAt, setPinAt] = useState<number>() // the widget with the focus, or whose menu has it
  const [news, setNews] = useState(0) // presses of New instruction
  const [storedView, setCrittersView] = usePersistent<CrittersView>(CRITTERS_VIEW, 'list')
  const base = patrolViews(b, links, q)
  const desk = useDesk<PatrolItem, PatrolView>({
    prefix: PREFIX,
    keys,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v => ({ mode: v, rows: base[v].groups.flatMap(g => g.rows) }),
    leads: { row: 'section:critters', route: CRITTERS_ROUTE },
  })
  const { cur, setSay } = desk
  const rt = useRuntime(cur?.kind === 'runtime')
  const views = withRuntime(base, runtimeParts(rt.reading, rt.tab), rt.reading ? upNow(rt.reading, rt.seen) : undefined)

  const start = useEffectEvent(() => {
    if (desk.landing) return
    if (desk.path && !pick) return desk.land({ view: 'home', key: desk.path })
    const key = pick ?? firstPick(base)
    if (key && !desk.remembers('home')) desk.pickIn('home', key)
  })
  useLayoutEffect(() => start(), [])

  const causes = causesOf(b)
  const cause = cur?.kind === 'cause' ? causes.find(c => causeKey(c) === cur.of) : undefined
  const pins = b.pins ? pinsOf(b.pins) : []
  const section = cur?.kind === 'section' ? SECTIONS.find(s => s === cur.of) : undefined
  if (pinAt !== undefined && (desk.hot || section !== 'pins')) setPinAt(undefined)
  const pin = section === 'pins' && !desk.hot ? pins.find(p => p.id === pinAt) : undefined
  const notice = cur?.kind === 'notice' ? noticesOf(b).at(Number(cur.of)) : undefined
  const feature = cur && featureOfRow(b, cur, cause)
  const link = cur?.kind === 'link' ? LINKS.find(p => p === cur.of) : undefined
  const block = cur && BLOCK_OF[cur.kind]
  // A headless `call` session has no terminal.
  const session = cause?.item
    ? b.sessions.find(s => !s.call && String(stepOf(s)?.item) === String(cause.item))
    : undefined
  const settings: RowAct[] = b.pins ? settingItems(pinsPlace(b.pins), pinsFold(b.pins)) : []

  const askOpen = !!cause && asking === cur?.key
  const setAsk = (on: boolean) => {
    setAsking(on && cur ? cur.key : '')
    if (!on) desk.toList()
  }
  // Start takes the focus, so Enter starts the chat with the default picks.
  useEffect(() => {
    if (!askOpen) return
    const frame = requestAnimationFrame(() =>
      [...document.querySelectorAll<HTMLElement>('[role="menu"] button')]
        .find(x => x.textContent.startsWith('Start'))
        ?.focus({ preventScroll: true }),
    )
    return () => cancelAnimationFrame(frame)
  }, [askOpen])

  const letterOf = (a: Act) => {
    if (a.id === 'ask') return 'a'
    return a.label === 'Dismiss' ? 'x' : undefined
  }
  const pinItems = pin && b.pins ? pinActs(pin, pins, pinsOrder(b.pins)) : []
  const newInstruction = () => setNews(n => n + 1)
  const gallery = storedView === 'gallery'
  const flipCritters = () => {
    // The focused row leaves with its view, so the record takes its focus.
    document.activeElement
      ?.closest('[data-desk-body]')
      ?.closest<HTMLElement>('[data-desk-detail]')
      ?.focus({ preventScroll: true })
    setCrittersView(gallery ? 'list' : 'gallery')
  }
  // What a section's own key does, on its button and in its menu.
  const sectionAct = (of: DeskSection): RowAct | undefined => {
    if (of === 'instructions')
      return { label: 'New instruction', letter: 'n', icon: <Plus className={i} />, onSelect: newInstruction }
    if (of === 'pins') return undefined
    const icon = gallery ? <List className={i} /> : <LayoutGrid className={i} />
    return { label: gallery ? 'List' : 'Gallery', letter: 'g', icon, onSelect: flipCritters }
  }
  const rowActs = (): RowAct[] => {
    const ctx = { b, checks: b.checks ?? [], run: b.mechanic_run }
    if (section) {
      const own = sectionAct(section)
      const full = openAct(`Open ${sectionTitle(section)} in full`, sectionHref(b, section))
      const open: RowAct = { ...full, short: 'Open in full', letter: 'o' }
      return own ? [own, open] : [open, ...settings]
    }
    if (cause) return causeActs(cause, ctx, () => setAsk(true)).map(a => ({ ...a, letter: letterOf(a) }))
    if (notice) return noticeActs(notice).map(a => ({ ...a, letter: letterOf(a) }))
    if (link && cur) return [openAct('Open ' + cur.title.toLowerCase(), href(...pageRoute(link)))]
    const to = (cur && problemOf(b, cur)?.to) ?? (feature && featureHref(feature.name))
    return [...(to ? [openAct('Open', to)] : []), ...(cur ? checkActs(b, cur) : [])]
  }
  const acts = [...rowActs(), ...(block ? [openFull(block)] : [])]

  // A section has none: Enter steps into its content.
  const mains = (): RowAct[] => {
    if (section) return []
    return cause || notice ? acts.filter(a => a.id && MAIN_ACTS.includes(a.id)) : acts
  }

  const mainLabel = mains().find(a => !a.disabled)?.label

  const press = (a: RowAct) => {
    if (a.disabled) return unavailable(a.disabled)
    if (!can.ok) return unavailable(can.reason ?? '')
    if (a.onSelect) return a.onSelect()
    if (!a.cmd) return
    void run(a.cmd, a.args).then(ok =>
      setSay({ text: a.label + (ok ? ' sent' : ' failed'), tone: ok ? 'done' : 'fail' }),
    )
  }
  const byLetter = (l: string) => acts.find(a => a.letter === l)
  const pickFirst = () => unavailable('Pick a widget first', 'idle')
  const away = pin ? pinItems.find(a => a.letter === 'x') : byLetter('x')
  const awayWord = pin ? 'unpin' : (away?.label.toLowerCase() ?? '')
  const awayArm = useDeskArm(desk, `${cur?.key}:${pin?.id ?? ''}:x`, away?.confirm)
  const pressAway = () => {
    if (section === 'pins' && !pin) return pickFirst()
    if (!away) return unavailable('Nothing to dismiss here', 'idle')
    awayArm.press(
      () => press(away),
      () => setSay(undefined),
    )
  }
  const pressAsk = () => {
    const ask = byLetter('a')
    if (ask) press(ask)
    else unavailable('Only a Garage row takes a question', 'idle')
  }
  const full = () => {
    if (section) return goHash(sectionHref(b, section))
    return block ? go(...blockRoute(block)) : false
  }

  const seqs = seenSeqs(causes, b.mechanic_run)
  const seenAll: RowAct = {
    label: 'Mark all seen',
    icon: <Eye className={i} />,
    cmd: 'cause-seen',
    args: { ids: seqs },
    disabled: seqs.length ? undefined : 'No Garage row to mark seen',
  }
  const pressS = () => {
    if (desk.view !== 'home') return unavailable('Garage is in home', 'idle')
    if (section !== 'pins') return press(seenAll)
    const size = pinItems.find(a => a.cmd === 'pin-size')
    if (size) press(size)
    else pickFirst()
  }
  const move = (label: string) => {
    const a = pinItems.find(x => x.label === label)
    if (a) press(a)
    else if (pin) edge(document.activeElement)
    else pickFirst()
  }

  const feeds = !!cause?.item || !!cause?.task || !!feature?.publishes?.length || link === 'events'
  const showFeed = feeds && desk.tab === 'activity'
  const feed = () => {
    if (cause?.item) return <Timeline filter={{ item: cause.item }} />
    if (cause?.task) return <Timeline filter={{ task: cause.task }} />
    return feature ? <EventRows key={feature.name} f={feature} plain /> : <Timeline filter={{}} />
  }
  const feedOf = () => {
    if (cause?.item) return `${cause.item_kind ?? 'item'} #${cause.item}`
    if (cause?.task) return 'task ' + cause.task
    return feature ? 'feature ' + feature.name : 'patrol'
  }

  const sectionBody = (of: DeskSection): ReactNode => {
    if (of === 'critters') return critters
    if (of === 'instructions') return <LazyInstructions desk={{ news }} />
    if (!b.pins) return <PinsSkeleton />
    return <DeskPins pins={pins} order={pinsOrder(b.pins)} settings={settings} onFocusPin={setPinAt} />
  }

  const body = (): ReactNode => {
    if (cause) return <CauseBody c={cause} run={b.mechanic_run} />
    if (notice) return <p className="max-w-[60rem] text-body break-words whitespace-pre-wrap">{notice.text}</p>
    if (link) return <LinkBody links={links} page={link} />
    if (cur?.kind === 'check') return <CheckText b={b} name={cur.of} />
    if (cur?.kind === 'job') return <JobText b={b} name={cur.of} />
    if (cur?.kind === 'feature' && feature) return <FeatureBody b={b} f={feature} />
    if (cur?.kind === 'ready') return <Fact text={`${b.features?.length ?? 0} features`} />
    return (
      <div className="-mx-3 -my-2.5">
        <RuntimeReply reading={rt.reading} err={rt.err} tab={rt.tab} compact />
      </div>
    )
  }

  const shown = cur && views[desk.view].groups.flatMap(g => g.rows).find(r => r.key === cur.key)
  const detail = shown && (
    <>
      <DeskRecord key={shown.key} item={shown} hot={!desk.hot}>
        <div data-desk-skip className="flex flex-none flex-wrap items-center gap-x-3 gap-y-1.5 px-3 pb-2">
          <div className="min-w-24 flex-1 text-12h">
            {section ? (
              <SectionMeta b={b} section={section} settings={settings} />
            ) : (
              <Meta
                items={[
                  shown.state && (
                    <ToneText key="state" tone={shown.tone}>
                      {shown.state}
                    </ToneText>
                  ),
                  shown.at && <Age key="age" epoch={shown.at} />,
                ]}
              />
            )}
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            {section ? (
              headButton(acts[0], false, true)
            ) : (
              <Actions acts={headActs(b, acts, mainLabel, cause, { open: askOpen, set: setAsk })} spacer={false} />
            )}
          </div>
        </div>
        {section && (
          <FlatBlocks.Provider value>
            <div data-desk-body className="min-h-0 overflow-y-auto border-t border-line">
              <Suspense fallback={<Skeleton />}>{sectionBody(section)}</Suspense>
            </div>
          </FlatBlocks.Provider>
        )}
        {!section && !showFeed && (
          <FlatBlocks.Provider value>
            <div
              data-desk-body
              className="flex min-h-0 flex-col gap-1.5 overflow-y-auto border-t border-line px-3 py-2.5 empty:hidden"
            >
              {link || shown.kind === 'runtime' ? (
                body()
              ) : (
                <RecordBox row={{ acts }} className="flex flex-col gap-1.5">
                  {body()}
                </RecordBox>
              )}
            </div>
          </FlatBlocks.Provider>
        )}
      </DeskRecord>
      {feeds && (
        <DeskFeedPane open={showFeed} folded={shown.yours} onToggle={() => desk.setTab(showFeed ? 'now' : 'activity')}>
          <p className="px-3 pb-1.5 text-meta text-mute">Events of {feedOf()}</p>
          {feed()}
        </DeskFeedPane>
      )}
    </>
  )

  return (
    <DeskShell
      desk={desk}
      keys={keys}
      q={q}
      setQ={setQ}
      views={views}
      list={
        <DeskGroups
          groups={listed(views[desk.view].groups)}
          q={q}
          {...desk.picking}
          idOf={groupId}
          rightOf={g => {
            const holds = g.rows.some(r => r.key === desk.cur?.key)
            if (g.id === 'pins') {
              if (!holds) return undefined
              const of = section ?? 'pins'
              const title = `Open ${sectionTitle(of)} in full`
              return <DeskButton keys="o" label="full" title={title} onPress={() => goHash(sectionHref(b, of))} />
            }
            const to = BLOCK_OF_GROUP[g.id]
            const open = () => to && go(...blockRoute(to))
            const seen = g.id === 'garage' && section !== 'pins' && !!seqs.length
            if (!to || !(seen || holds)) return undefined
            return (
              <>
                {seen && <DeskButton keys="s" label="mark all seen" onPress={pressS} />}
                {holds && <DeskButton keys="o" label="full" title={`Open ${to} in full`} onPress={open} />}
              </>
            )
          }}
        />
      }
      detail={detail}
      tabbed={false}
      feeds={feeds}
      acts={acts}
      cmds={{
        main: [],
        labels: mains().map(a => a.label),
        stops: ['Cancel', UNPIN, 'Restart'],
        into: section && { pins: 'widgets', instructions: 'instructions', critters: 'critters' }[section],
      }}
      deeper={section === 'critters' ? { label: 'Critters', run: () => go(...CRITTERS_ROUTE) } : undefined}
      asker={() => ({ from: 'patrol' })}
      terminal={session && (() => openSession(session, b.rollouts))}
      ownKeys={[
        { code: 'KeyS', once: true, run: pressS },
        { code: 'KeyX', once: true, run: pressAway },
        { code: 'KeyA', once: true, run: pressAsk },
        { code: 'KeyO', once: true, run: full },
        ...(section === 'instructions' ? [{ code: 'KeyN', once: true, run: newInstruction }] : []),
        ...(section === 'critters' ? [{ code: 'KeyG', once: true, run: flipCritters }] : []),
        { code: 'ArrowUp', shift: true, run: () => move('Move up') },
        { code: 'ArrowDown', shift: true, run: () => move('Move down') },
      ]}
      ownHints={[
        !!away && {
          keys: 'x',
          label: awayArm.armed ? (away.confirm ?? '') : awayWord,
          tone: awayArm.armed ? 'fail' : undefined,
          keep: awayArm.armed,
          onPress: pressAway,
        },
        !!pin && { keys: 's', label: 'size', onPress: pressS },
        pins.length > 1 && !!pin && { keys: '⇧↑↓', label: 'order' },
        section === 'instructions' && { keys: 'n', label: 'new', onPress: newInstruction },
        section === 'critters' && { keys: 'g', label: gallery ? 'list view' : 'gallery', onPress: flipCritters },
        !!byLetter('a') && { keys: 'a', label: 'ask', onPress: pressAsk },
        // On another row `o` stands in the picked group's head alone: the line has no room for it at 1280.
        !!section && !pin && { keys: 'o', label: 'full', onPress: () => void full() },
      ]}
      armedKey={
        awayArm.armed
          ? {
              key: 'x',
              label: away?.label,
              at: () => (pin && document.querySelector<HTMLElement>(`[data-pin="${pin.id}"]`)) || undefined,
            }
          : undefined
      }
      extras={[]}
      commands={[seenAll, ...(section === 'pins' ? [] : settings), ...actMenu(heroActs).filter(a => !a.info)]}
      links={BLOCKS.filter(x => x !== (section === 'pins' ? 'Pins' : block)).map(openFull)}
      landOf={anchor => landingOf(b, base, anchor)}
      filterId={FILTER_ID}
    />
  )
}
