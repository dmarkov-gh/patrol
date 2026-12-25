import clsx from 'clsx'
import { type LucideIcon } from 'lucide-react'
import { MotionConfig } from 'motion/react'
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import { Toaster } from 'sonner'

import { fixtureState } from '../fixtures/fixture'
import { PageSection } from '../lib/commit-trail'
import { isFeaturePath, routeOf } from '../lib/hash'
import { OFFLINE_WHY } from '../lib/state'
import {
  LayoutContext,
  PanelContext,
  href,
  useAnchor,
  useMeasuredLayout,
  useNarrow,
  usePageReport,
  streamRoutes,
  useRoute,
  useSearch,
  useShortWindow,
  go,
} from '../lib/route'
import { covers, FeatureSurface, OWN_UI, useHealth, useNow, usePersistent } from '../lib/store'
import { moved as movedPages, registryLoaded } from '../lib/registry'
import { stewardRoute } from '../pages/steward/route'
import { DIFF_LEVEL, NOW, PART, TASK_TAB_IDS } from '../pages/task/tabs'
import { patrolRoute } from '../pages/areas/route'
import { teamRoute } from '../pages/team-route'
import {
  CRITTERS_ROUTE,
  FEATURE_PAGES,
  featureLabel,
  isBlockView,
  memberRoute,
  pageRoute,
  pageTitle,
} from '../pages/patrol/feature-pages'
import { useOutcomes } from '../features/events'
import { LazyKit as Kit, isKit, KIT_PAGE, kitRoute } from '../features/page'
import { PairPage, PasskeyBlock } from '../features/remote'
import { fullPhone, installedFixture, onTailnet, tailnetToken } from '../lib/entry'
import { LazyInspector as Inspector, LazyReviewPage as ReviewPage } from '../features/reviews'
import { Foreman, TASK_VIEWS, taskViewTitle, FILTER_ID } from '../features/tasks'
import {
  useCmuxLinks,
  useDocumentTitle,
  useFollowFocus,
  useScrollTop,
  useCanonicalRoute,
  useShortcuts,
  useTextSize,
  useTheme,
  useToastDismiss,
  KeyListContext,
  overlayOpen,
  visible,
} from './hooks'
import {
  blockKey,
  focusedBlock,
  frameBlock,
  frameFirst,
  guardHeldKeys,
  guardSpace,
  holdHeroStop,
  leaveField,
  stepOverMenus,
  upLevel,
  type At,
} from './blocks'
import { crumbs, memberLabel, pageFeature } from './crumbs'
import { HOME, NAV, navActive, navLabel } from './nav'
import { HERO_FOLD, HeroBand, HeroStandIn } from '../scene/hero'
import { KeyOutward } from '../ui/cmd'
import { CrumbsContext, goBack, HeadActsContext, PageMenuContext } from '../ui/page-head'
import { RemoteChats } from '../ui/remote-chats'
import { DeskSkeleton, PageSkeleton } from '../ui/skeleton'
import { Tips } from '../ui/tip'
import { DownScreen, NarrowScreen } from './broken'
import { COLUMN_ID } from './changes'
import { ErrorBoundary } from './error-boundary'
import { Header, pillOf } from './header'
import { noAction, watchKeys } from './key-echo'
import { KeyHints } from './key-hints'
import { KeyList } from './keys'
import { NavFlashContext, useNavFlash, type Flash } from './nav-marks'
import { Palette } from './palette'
import { usePresence } from './presence'
import { usePushRow } from './push-row'
import { useWalk, WalkBar, WalkContext, type DeskPage } from './walk'
import { moveGroups, moveStops, type MoveEntry } from './your-move'

import type { Board } from '../lib/types'
import type { ActList, MenuItem } from '../ui/menu'

const HeroMenu = lazy(() => import('./block-layer').then(m => ({ default: m.HeroMenu })))
const PageMenu = lazy(() => import('./block-layer').then(m => ({ default: m.PageMenu })))
const PageFooter = lazy(() => import('./block-layer').then(m => ({ default: m.PageFooter })))
const PageKeys = lazy(() => import('./block-layer').then(m => ({ default: m.PageKeys })))
const Steward = lazy(() => import('../pages/steward/page').then(m => ({ default: m.Steward })))
const TaskPage = lazy(() => import('../pages/task/page').then(m => ({ default: m.TaskPage })))
const TaskColumns = lazy(() => import('../pages/task-columns').then(m => ({ default: m.TaskColumns })))
const PatrolSection = lazy(() => import('../pages/areas/page').then(m => ({ default: m.PatrolSection })))

const NO_STOPS: MoveEntry[] = []

const inCmux = new URLSearchParams(location.search).get('in') === 'cmux'

// The `⋯` item that leads from a page to its feature.
function featureMenu(name?: string, Icon?: LucideIcon): MenuItem[] {
  if (!name) return []
  const to = href('patrol', 'feature', name)
  return [{ label: `${featureLabel(name)} feature`, icon: Icon && <Icon className="size-3.5" />, href: to }]
}

// `bar`: the page has a hero, which the Bridge header stands in; `path`: the route is drawn as columns.
type Ctx = { route: string[]; q: string; setQ: (q: string) => void; bar: boolean; path: boolean }
type Canonical = { to: string[]; anchor?: string }

const later = (page: ReactNode, bar = false) => (
  <Suspense
    fallback={
      <>
        {bar && <HeroStandIn />}
        <PageSkeleton />
      </>
    }
  >
    {page}
  </Suspense>
)

const onSurface = (feature: 'tasks' | 'reviews', page: ReactNode) => (
  <FeatureSurface.Provider value={feature}>{page}</FeatureSurface.Provider>
)

const foremanPage = ({ route, q, setQ }: Ctx) =>
  onSurface('tasks', <Foreman view={route[1]} sub={route[2]} q={q} setQ={setQ} />)

const taskPage = (c: Ctx) => {
  const [, key, tab, sub] = c.route
  if (!key) return foremanPage(c)
  if (!c.path) return onSurface('tasks', later(<TaskPage key={key} taskKey={key} tab={tab} sub={sub} />))
  return onSurface('tasks', <Foreman q={c.q} setQ={c.setQ} path={<TaskColumns key={key} route={c.route.slice(1)} />} />)
}

// The inspector's views; any other second part of a reviews route is a review id.
const INSPECTOR_VIEWS = ['board', 'auto', 'banter']

const PAGES = new Map<string, (c: Ctx) => ReactNode>([
  ['task', taskPage],
  ['tasks', foremanPage],
  [
    'reviews',
    ({ route, q, setQ, bar }) =>
      onSurface(
        'reviews',
        later(
          route[1] && !INSPECTOR_VIEWS.includes(route[1]) ? (
            <ReviewPage key={route[1]} id={route[1]} />
          ) : (
            <Inspector view={route[1]} q={q} setQ={setQ} />
          ),
          bar,
        ),
      ),
  ],
  [
    'patrol',
    ({ route, q, setQ, bar }) => later(<PatrolSection view={route[1]} rest={route.slice(2)} q={q} setQ={setQ} />, bar),
  ],
  [
    'issues',
    ({ route, q, setQ, bar }) =>
      later(<Steward id={route[1] === 'issue' ? route[2] : undefined} view={route[1]} q={q} setQ={setQ} />, bar),
  ],
])

// The title of a feature page route: the page it owns, a repo card's path; none for any other feature.
function featureTitle(route: string[]): string | undefined {
  const [, , name, page] = route
  if (!page || FEATURE_PAGES[page] !== name) return undefined
  return page === 'list' && route.length > 4 ? route.slice(4).join('/') : pageTitle(page)
}

export function viewTitle(route: string[], _b: Board | null): string {
  const [s = '', id, n] = route
  if (isKit(route)) return 'UI kit'
  if (s === 'task' && id) return id
  if (s === 'tasks' && id && TASK_VIEWS.includes(id) && id !== 'board') return taskViewTitle(id, n) || 'Tasks'
  if (s === 'reviews' && id && !INSPECTOR_VIEWS.includes(id)) return 'Review ' + id
  if (s === 'issues' && id === 'issue' && n) return '#' + n
  if (s === 'patrol' && id === 'critters') return (n && memberLabel(n)) || 'Critters'
  if (s === 'patrol' && isBlockView(id)) return id.charAt(0).toUpperCase() + id.slice(1)
  if (s === 'patrol' && id === 'record' && n && route[3]) return n + ' ' + route[3]
  if (s === 'patrol' && id === 'feature' && route[3] === 'record' && route[4] && route[5])
    return route[4] + ' ' + route[5]
  const page = s === 'patrol' && id === 'feature' ? featureTitle(route) : undefined
  if (page) return page
  const active = navActive(route)
  const item = NAV.find(x => x.id === active)
  return item ? navLabel(item) : 'Tasks'
}

const MAX_DEPTH = new Map([
  ['tasks', 3],
  ['reviews', 2],
  ['task', 5],
  ['issues', 5],
  ['patrol', 9],
])

// Removed pages and the section of the tasks page that replaced them.
const MOVED = new Map([
  ['chats', 'tasks-chats'],
  ['ship', 'tasks-progress'],
])

// The old sections, named by the registry's `moved`, and the steward's old section, split between the issues page and
// Patrol, which took the areas, security and instructions.
function renamed(route: string[]): string[] | null {
  const [section, ...rest] = route
  const now = movedPages()[section]
  if (now) return [now, ...rest]
  const [view] = rest
  if (section === 'issues' && view === 'instructions') return pageRoute('instructions')
  if (section !== 'steward') return null
  if (view === 'instructions') return pageRoute('instructions')
  if (view === 'areas' || view === 'area') return ['patrol', ...rest]
  if (view === 'security') return memberRoute('guard', 'security')
  return ['issues', ...rest]
}

// The tasks route a view shows: a card's page, a Jira group's by its name; any other view shows the main page.
function tasksRoute(r: string[]): string[] {
  const [, view, name] = r
  if (view === 'group') return name ? ['tasks', view, name] : ['tasks']
  return TASK_VIEWS.includes(view) ? ['tasks', view] : ['tasks']
}

// A task's route: the levels only its columns have give way to the block of the page without them.
function taskRoute(route: string[], bridge: boolean): Canonical {
  const [, id, tab, sub, level] = route
  if (!id) return { to: [HOME] }
  if (!tab || !TASK_TAB_IDS.includes(tab)) return { to: route.slice(0, 2) }
  const diff = tab === PART && !!sub && level === DIFF_LEVEL
  if (bridge) return { to: route.slice(0, diff ? 5 : 4) }
  if (tab === NOW) return { to: route.slice(0, 2) }
  return { to: route.slice(0, 4), anchor: diff ? 'part-diff' : undefined }
}

// The route whose page `route` shows: a URL that shows something else is replaced by it.
export function canonicalRoute(route: string[], bridge = false, search = ''): Canonical {
  const [section = ''] = route
  if (!section) return { to: route }
  const item = new URLSearchParams(search).get('item') ?? undefined
  if (isKit(route)) return { to: kitRoute(route[4], route[5], item) }
  if (section === KIT_PAGE) return { to: kitRoute(route[1], route[2], item) }
  if (section === 'team' || section === 'critters') return { to: teamRoute(route) }
  if (section === 'gallery') return { to: CRITTERS_ROUTE }
  const moved = MOVED.get(section)
  if (moved) return { to: [HOME], anchor: moved }
  const old = renamed(route)
  if (old) return canonicalRoute(old, bridge)
  if (!PAGES.has(section)) return { to: registryLoaded() ? [] : route }
  const r = route.slice(0, MAX_DEPTH.get(section) ?? 1)
  if (section === 'task') return taskRoute(r, bridge)
  if (section === 'issues') return { to: stewardRoute(r) }
  if (section === 'patrol') return { to: patrolRoute(r) }
  if (section === 'tasks') return { to: tasksRoute(r) }
  return { to: r }
}

// The list pages run edge to edge in a panel; an issues or Patrol sub-page and a leader board keep a margin.
export function isFlush(panel: boolean, route: string[]): boolean {
  if (!panel) return false
  const [section = '', id] = route
  if (section === '') return true
  if (id === 'banter' && ['issues', 'tasks', 'reviews'].includes(section)) return true
  if (section === 'patrol' && id === 'critters') return route[3] !== 'security'
  if (section === 'patrol' && isBlockView(id)) return true
  if (section === 'patrol' && id === 'feature') return route[2] === 'repositories' && route[3] === 'list'
  if (section === 'issues' || section === 'patrol') return !id
  if (section === 'tasks') return !id || !TASK_VIEWS.includes(id)
  if (section === 'reviews') return id !== 'board'
  return true
}

// The routes Bridge draws as columns under a leader's hero.
function pathOf(route: string[]): 'critters' | 'feature' | 'task' | undefined {
  if (route[0] === 'task' && route[1]) return 'task'
  if (route[0] === 'patrol' && route[1] === 'critters') return 'critters'
  return isFeaturePath(route) ? 'feature' : undefined
}

const isPath = (route: string[]) => !!pathOf(route)

// The pages that open with a hero band run edge to edge in Bridge too.
export function bridgeFlush(route: string[]): boolean {
  const [section = '', id] = route
  if (section === 'tasks') return !id
  if (section === 'patrol') return !id || isPath(route)
  if (section === 'issues') return !id || id === 'issue'
  if (section === 'reviews') return !id || !INSPECTOR_VIEWS.includes(id)
  return false
}

const MAIN_SECTIONS = new Set(['patrol', 'issues', 'tasks', 'reviews'])

// Home and the four pages of the header's tabs: the top, where Esc has nowhere to go back to.
export const isMainRoute = ([section = '', id]: string[]): boolean => !section || (MAIN_SECTIONS.has(section) && !id)

// A sub-page's name in its footer: the task, or what the route opens in its section.
const shortPage = ([section = '', id = '', name = '']: string[]) => (section !== 'task' && name) || id || section

const DESK_PAGES: readonly DeskPage[] = ['tasks', 'issues', 'reviews', 'patrol']

// The desk a sub-page belongs to.
const deskOf = (route: string[]): DeskPage => DESK_PAGES.find(p => p === navActive(route)) ?? 'tasks'

// The page a hash shows, home as the tasks page, a task's tabs and parts as the task, a member's as the member.
function pageOf(hash: string): string {
  const { to } = canonicalRoute(routeOf(hash))
  if (to[0] === 'task') return to.slice(0, 2).join('/')
  return (isPath(to) ? to.slice(0, 3) : to).join('/') || 'tasks'
}

// Moves the header's host, which gives a focused control inside it the focus back.
function seat(host: HTMLElement, to: HTMLElement | null) {
  if (!to || host.parentElement === to) return
  const held = document.activeElement
  to.append(host)
  if (held instanceof HTMLElement && host.contains(held)) held.focus({ preventScroll: true })
}

// One element that holds the Bridge header: it moves between the hero's slot and its place above the page, so the
// header is never mounted anew. `down` keeps it above.
function useHeaderHost(down: boolean) {
  const [host] = useState(() => {
    const el = document.createElement('div')
    el.className = 'contents'
    return el
  })
  const above = useRef<HTMLDivElement>(null)
  const slot = useRef<HTMLElement | null>(null)
  const kept = useRef(down)
  // React clears a ref before it removes the element, so the header leaves a hero with its focus.
  const take = useCallback(
    (el: HTMLElement | null) => {
      slot.current = el
      seat(host, (!kept.current && el) || above.current)
    },
    [host],
  )
  useLayoutEffect(() => {
    kept.current = down
    seat(host, (!down && slot.current) || above.current)
  })
  return { host, above, take }
}

function Connecting({ connected, bridge }: { connected: boolean; bridge?: boolean }) {
  const label = connected ? 'Loading the board…' : 'Waiting for patrol…'
  if (bridge) return <DeskSkeleton label={label} />
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-32 text-faint">
      <div className="size-10 animate-spin rounded-full border-2 border-line border-t-accent" />
      {label}
    </div>
  )
}

function StaleBanner({ connected, at, link }: { connected: boolean; at: number; link: ReturnType<typeof pillOf> }) {
  const now = useNow(1000)
  return (
    <div
      className={`t-${link.tone} flex items-center gap-3 border-b border-line bg-[var(--t)]/10 px-4 py-1.5 text-body`}
    >
      <span>
        <span className="font-medium text-[var(--t)]">{link.text}</span>
        {connected ? ` · no update from patrol for ${Math.floor((now - at) / 60000)}m` : ` · ${OFFLINE_WHY}, retrying`}
      </span>
    </div>
  )
}

const FIXTURE_FLASH: Record<string, Partial<Record<string, Flash>>> = {
  'flash-ok': { patrol: 'ok', issues: 'ok' },
  'flash-fail': { patrol: 'fail', tasks: 'fail' },
}
const FIXTURE_STATE = fixtureState() ?? ''

// The fixture page's `?state=crash` and `?state=page-crash`: a render error for the root or the page ErrorBoundary.
function Crash(): ReactNode {
  throw new Error("TypeError: Cannot read properties of undefined (reading 'jobs')")
}

const UNDER_STATUS = { top: 'calc(var(--safe-top) + 8px)' }

// A paired phone's header is at the bottom, so its toasts come from the top.
const Toasts = ({ dark }: { dark: boolean }) => (
  <Toaster
    theme={dark ? 'dark' : 'light'}
    position={fullPhone() ? 'top-right' : 'bottom-right'}
    offset={fullPhone() ? UNDER_STATUS : undefined}
    mobileOffset={fullPhone() ? UNDER_STATUS : undefined}
    richColors
    toastOptions={{ className: 'cursor-pointer' }}
  />
)

// The preview has no device insets: the installed states draw an iPhone's.
if (installedFixture()) {
  document.documentElement.style.setProperty('--safe-top', '47px')
  document.documentElement.style.setProperty('--safe-bottom', '34px')
}

// A phone on its entry reads the full page once paired, and the pair page until then.
export function App() {
  if (onTailnet() && !tailnetToken()) return <PairPage />
  return <Desk />
}

function Desk() {
  const route = useRoute()
  const { b, connected, stale, at, gone, lostAt } = useHealth()
  const [, , dark] = useTheme()
  useTextSize(b)
  const [taskFind, setTaskFind] = useState('')
  const [issueFind, setIssueFind] = useState('')
  const [reviewFind, setReviewFind] = useState('')
  const [patrolFind, setPatrolFind] = useState('')
  const [palette, setPalette] = useState(false)
  const [shell, setShell] = useState<HTMLDivElement | null>(null)
  const layout = useMeasuredLayout(shell)
  const panel = layout.kind === 'lookout'
  const narrow = useNarrow()
  if (narrow && palette) setPalette(false)
  const mainRef = useScrollTop(route)
  const anchor = useAnchor()

  // The UI kit is its own tab, and a phone is not the Mac's: neither reports a route or follows a focus.
  const kit = isKit(route)
  const phone = fullPhone()
  const alone = kit || phone
  usePageReport(PAGES.has(route[0] ?? '') ? route : [HOME], inCmux && !alone, b?.token ?? '')
  useFollowFocus(b, route, !alone)
  useCmuxLinks(inCmux)
  usePresence(!kit)
  usePushRow(b && covers(b, streamRoutes(route)) ? b : null)
  useToastDismiss()
  useOutcomes()
  const [keys, setKeys] = useState(false)
  if (narrow && keys) setKeys(false)
  const [section = ''] = route
  const home = section === ''
  const onTasks = home || section === 'tasks' || (section === 'task' && !route[1])
  const tasksDesk = !panel && (home || (section === 'tasks' && !TASK_VIEWS.includes(route[1] ?? '')))
  const issuesDesk = !panel && section === 'issues' && !route[1]
  const reviewsDesk = !panel && section === 'reviews' && !route[1]
  const patrolDesk = !panel && section === 'patrol' && !route[1]
  const desk = tasksDesk || issuesDesk || reviewsDesk || patrolDesk
  const drawn = panel || kit ? undefined : pathOf(route)
  const path = !!drawn
  const filled = desk || path
  // The find text and its owner; no other page has one.
  let [q, setQ] = ['', setTaskFind]
  if (onTasks) q = taskFind
  else if (issuesDesk) [q, setQ] = [issueFind, setIssueFind]
  else if (reviewsDesk) [q, setQ] = [reviewFind, setReviewFind]
  else if (patrolDesk) [q, setQ] = [patrolFind, setPatrolFind]
  const openPage = (n: number) => {
    const { id } = NAV[n - 1]
    if (isMainRoute(route) && navActive(route) === id) noAction()
    go(id)
  }
  // The routes whose page has a hero, which the Bridge header stands in.
  const bar = !panel && (filled || bridgeFlush(route))
  const blocks = !panel && !gone
  const sub = !panel && !kit && !filled
  useEffect(() => (sub ? guardHeldKeys() : undefined), [sub])
  const deskPage =
    (tasksDesk && 'tasks') ||
    (issuesDesk && 'issues') ||
    (reviewsDesk && 'reviews') ||
    (patrolDesk && 'patrol') ||
    undefined
  const bridgeKeys = !panel && !kit && !narrow && !gone
  // Before the walk's layout effect, so a key is heard ahead of every listener that answers it.
  const heard = useEffectEvent(() => bridgeKeys)
  useLayoutEffect(() => watchKeys(() => heard()), [])
  const render = PAGES.get(section) ?? (home ? foremanPage : undefined)
  const ready = !!render && !!b && covers(b, streamRoutes(route))
  const opensFirst = sub && bridgeKeys && ready
  const address = route.join('/')
  const openFirst = useEffectEvent(() => (anchor ? undefined : frameFirst()))
  useEffect(() => (opensFirst ? openFirst() : undefined), [opensFirst, address])
  const stops = useMemo(() => (b && !kit ? moveStops(moveGroups(b)) : NO_STOPS), [b, kit])
  const walk = useWalk({
    stops,
    route,
    panel,
    keys: bridgeKeys,
    top: isMainRoute(route),
    desk: deskPage,
    main: mainRef,
    pageOf,
  })
  const { host, above, take } = useHeaderHost(gone)
  const told = useRef<{ hero: ActList; head: ActList }>({ hero: [], head: [] })
  const titleActs = () => [...told.current.hero, ...told.current.head]
  const [menu, setMenu] = useState<{ acts: ActList; all: boolean }>()
  const [keysAt, setKeysAt] = useState<At>()
  const [heroFold] = usePersistent(HERO_FOLD, false)
  const short = useShortWindow()
  const folded = filled && (heroFold || short)
  const band = useMemo(
    () => ({ slot: take, report: (a: ActList) => void (told.current.hero = a), folded }),
    [take, folded],
  )
  const headActs = useCallback((a: ActList) => void (told.current.head = a), [])
  const openActs = (all: boolean) => setMenu({ acts: sub ? titleActs() : told.current.hero, all })
  const onSpace = useEffectEvent(() => openActs(false))
  const spaced = blocks && !kit
  const stepped = sub || spaced
  useEffect(() => (stepped ? stepOverMenus() : undefined), [stepped])
  useEffect(() => (spaced && !sub ? holdHeroStop() : undefined), [spaced, sub])
  // A desk opens the actions by its own Space key.
  useEffect(() => (spaced ? guardSpace(sub ? () => onSpace() : undefined) : undefined), [spaced, sub])
  const up = () => {
    if (!gone && upLevel()) return
    if (sub) walk.toDesk(deskOf(route))
  }
  // A menu over the columns keeps the palette closed.
  const togglePalette = () => {
    const held = path && overlayOpen()
    setPalette(p => !narrow && !p && !held)
  }
  const toggleKeys = () => {
    if (!keys) setKeysAt(focusedBlock())
    setKeys(!keys)
  }
  useShortcuts({
    up: panel ? undefined : up,
    leaveField: sub ? leaveField : undefined,
    blockKey: blocks ? e => blockKey(e, openActs) : undefined,
    focusCrew: blocks
      ? () => {
          if (!frameBlock('crew')) noAction()
        }
      : undefined,
    togglePalette,
    clearFilter: () => {
      setQ('')
      const field = document.activeElement
      const focused = field instanceof HTMLElement && field.id === FILTER_ID
      if (focused) field.blur()
      return focused || !!q
    },
    focusFilter: () => {
      const field = document.getElementById(FILTER_ID) ?? visible('main [data-page-search]').at(0)
      // A closed search is a button.
      if (field instanceof HTMLButtonElement) field.click()
      else if (field) field.focus()
      else noAction()
    },
    openPage,
    toggleKeys,
    back: goBack,
    keysOpen: keys,
    enabled: !kit && !narrow,
  })
  const canon = canonicalRoute(route, !panel, useSearch())
  useCanonicalRoute(route, canon.to, anchor || canon.anchor)
  useDocumentTitle(viewTitle(route, b) + (connected ? '' : ' · disconnected'))

  const link = pillOf({ b: null, connected, stale })
  const liveFlash = useNavFlash(b)
  const flash = FIXTURE_FLASH[FIXTURE_STATE] ?? liveFlash
  const feature = pageFeature(route, b)
  const featureName = feature?.to[2]
  const FeatureMark = feature?.icon
  // A stable value: the leader heroes read it.
  const pageMenu = useMemo(() => featureMenu(featureName, FeatureMark), [featureName, FeatureMark])

  if (kit)
    return (
      <>
        <PanelContext.Provider value={false}>
          <main className="h-full">
            {b ? later(<Kit section={route[4]} slug={route[5]} />) : <Connecting connected={connected} />}
          </main>
        </PanelContext.Provider>
        <Tips />
      </>
    )

  const header = (
    <Header
      panel={panel}
      route={route}
      b={b}
      link={{ connected, stale }}
      onPalette={() => setPalette(true)}
      bar={bar}
      folded={folded && !gone}
    />
  )

  const ctx: Ctx = { route, q, setQ, bar, path }
  // A task's columns share the tasks page's element, so the hero stays.
  const wrapper = drawn === 'task' ? 'tasks' : section
  const page = (
    <KeyListContext.Provider value={toggleKeys}>
      <WalkContext.Provider value={walk}>{render?.(ctx)}</WalkContext.Provider>
    </KeyListContext.Provider>
  )

  return (
    <MotionConfig reducedMotion="user">
      <LayoutContext.Provider value={layout}>
        <NavFlashContext.Provider value={flash}>
          {FIXTURE_STATE === 'crash' && <Crash />}
          {narrow && <NarrowScreen width={narrow.width} target={narrow.target} />}
          <div id={COLUMN_ID} inert={!!narrow} className="flex h-full flex-col">
            <div
              ref={setShell}
              className={clsx('@container flex min-h-0 flex-1 flex-col', phone && 'pt-[var(--safe-top)]')}
            >
              {!phone && panel && header}
              {!panel && <div ref={above} className={bar ? 'mx-auto w-full max-w-page' : 'contents'} />}
              {!panel && createPortal(header, host)}
              {!panel && !gone && (!connected || stale) && <StaleBanner connected={connected} at={at} link={link} />}
              {b?.ui && OWN_UI && b.ui !== OWN_UI && (
                <div className="t-you flex items-center gap-3 border-b border-line bg-[var(--t)]/10 px-4 py-1.5 text-body">
                  <span className="flex-1">The page is older than patrol</span>
                  <button type="button" className="cursor-pointer underline" onClick={() => location.reload()}>
                    Reload
                  </button>
                </div>
              )}
              {phone && <PasskeyBlock />}
              <main
                ref={mainRef}
                className={clsx('flex-1 [scrollbar-gutter:stable] overflow-auto', !phone && 'pb-[var(--safe-bottom)]')}
              >
                {gone && <DownScreen lostAt={lostAt} at={b ? at : 0} />}
                <div className={gone ? 'hidden' : 'contents'}>
                  <div
                    key={path ? wrapper : section + (route[1] ?? '')}
                    data-sub-block={sub ? shortPage(route) : undefined}
                    className={clsx(
                      'mx-auto',
                      !bar && 'animate-[enter_.18s_ease-out]',
                      !panel && 'max-w-page',
                      !panel && !filled && ready && (bridgeFlush(route) ? 'pb-12' : 'px-6 py-6'),
                      (filled || (!panel && !ready)) && 'flex h-full flex-col',
                      !panel && section === 'patrol' && !filled && 'flex min-h-full flex-col',
                      panel && (isFlush(panel, route) ? '' : 'px-3 py-3'),
                    )}
                  >
                    <PageSection section={navActive(route)}>
                      <ErrorBoundary resetKey={route.join('/')}>
                        {FIXTURE_STATE === 'page-crash' && <Crash />}
                        <HeroBand.Provider value={panel ? null : band}>
                          {ready ? (
                            <CrumbsContext.Provider value={path ? [] : crumbs(route, b)}>
                              <PageMenuContext.Provider value={pageMenu}>
                                <KeyOutward.Provider value={sub || path}>
                                  <HeadActsContext.Provider value={panel ? null : headActs}>
                                    {page}
                                  </HeadActsContext.Provider>
                                </KeyOutward.Provider>
                              </PageMenuContext.Provider>
                            </CrumbsContext.Provider>
                          ) : (
                            <>
                              {bar && <HeroStandIn />}
                              <Connecting connected={connected} bridge={!panel} />
                            </>
                          )}
                        </HeroBand.Provider>
                      </ErrorBoundary>
                    </PageSection>
                  </div>
                </div>
              </main>
              {sub && !gone && (
                <div className="mx-auto min-h-8 w-full max-w-page flex-none">
                  <Suspense>
                    <PageFooter
                      key={route.join('/')}
                      walk={walk}
                      page={shortPage(route)}
                      to={navLabel(NAV.find(x => x.id === deskOf(route)) ?? NAV[0])}
                      acts={titleActs}
                      route={route}
                      onActs={openActs}
                      onUp={up}
                      onKeys={toggleKeys}
                    />
                  </Suspense>
                </div>
              )}
              {walk.bar && !gone && <WalkBar walk={walk} />}
              {phone && !gone && <RemoteChats key={route.join('/')} sessions={b?.sessions ?? []} />}
              {phone && header}
            </div>
            <Palette open={palette} setOpen={setPalette} b={b} link={{ connected, stale }} />
            {menu && (
              <Suspense>
                {sub ? (
                  <PageMenu
                    {...menu}
                    route={route}
                    onAll={() => setMenu({ ...menu, all: true })}
                    onClose={() => setMenu(undefined)}
                  />
                ) : (
                  <HeroMenu acts={menu.acts} route={route} onClose={() => setMenu(undefined)} />
                )}
              </Suspense>
            )}
            <KeyList open={keys} setOpen={setKeys} desk={deskPage} path={drawn} bridge={!panel} main={blocks}>
              {sub && !gone && (
                <Suspense>
                  <PageKeys acts={titleActs} route={route} at={keysAt} />
                </Suspense>
              )}
            </KeyList>
            <KeyHints enabled={!kit && !narrow} openPage={openPage} />
            <Tips />
            {!narrow && <Toasts dark={dark} />}
          </div>
        </NavFlashContext.Provider>
      </LayoutContext.Provider>
    </MotionConfig>
  )
}
